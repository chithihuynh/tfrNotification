package workflows

import (
	"time"

	"go.temporal.io/sdk/workflow"

	"github.com/chithihuynh/tfrNotification/internal/activities"
	"github.com/chithihuynh/tfrNotification/internal/telegram"
)

// continueAsNewAfterSyncs bounds history growth. A TFR amended many times over
// weeks would otherwise accumulate an unbounded event history; at this many
// handled sync signals the workflow restarts, carrying the thread root and the
// record of what has already been posted.
const continueAsNewAfterSyncs = 200

// waitResult is the outcome of one wait, which decides what the caller does next.
type waitResult int

const (
	// waitTimer: the deadline arrived (or had already passed).
	waitTimer waitResult = iota
	// waitContinue: a signal was handled and the caller should wait again.
	waitContinue
	// waitDone: the workflow has said its last word and should return.
	waitDone
)

// TFRLifecycleWorkflow tracks exactly one TFR for exactly as long as it exists.
//
// The shape of a run:
//
//	post "New TFR"                (once, ever; carried across ContinueAsNew)
//	  |
//	  +-- wait for start ---------> post "TFR now ACTIVE"
//	  |     (skipped when the TFR is already in effect)
//	  |
//	  +-- wait for end ----------> post "TFR ended"
//	        or a removed signal --> post "TFR cancelled"
//	        or a sync signal -----> post "TFR updated", reset timers, loop
//
// A TFR with no end time has no expiry timer at all and simply waits for a
// signal, which is how "until further notice" wildfire TFRs stay open for weeks.
func TFRLifecycleWorkflow(ctx workflow.Context, in activities.LifecycleInput) error {
	log := workflow.GetLogger(ctx)

	s := &lifecycleState{
		notamID:     in.NotamID,
		snapshot:    in.Snapshot,
		rootMsgID:   in.RootMessageID,
		announced:   in.Announced,
		postedSteps: copySteps(in.PostedSteps),
		syncCount:   in.SyncCount,
		updateCount: in.UpdateCount,

		announcedWhilePending: in.AnnouncedWhilePending,
	}

	if err := workflow.SetQueryHandler(ctx, activities.QueryState, s.query); err != nil {
		return err
	}

	syncCh := workflow.GetSignalChannel(ctx, activities.SignalSync)
	removedCh := workflow.GetSignalChannel(ctx, activities.SignalRemoved)

	actx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
		RetryPolicy:         activities.DefaultRetryPolicy(),
	})
	s.ctx, s.actx = ctx, actx

	// Drain the sync signal that necessarily accompanies SignalWithStart. Its
	// fingerprint matches our input on a fresh start, so it is a no-op; it only
	// matters if a modification landed between start and first execution.
	s.drainSyncs(syncCh)

	// --- 1. Announce -------------------------------------------------------
	if !s.announced {
		now := workflow.Now(ctx).UTC()
		// Remember whether there is still a start transition to report. This
		// has to be captured here, at announcement time, because by the time we
		// reach step 2 the clock may have moved past the start.
		s.announcedWhilePending = now.Before(s.snapshot.TFR.Start)

		id, err := s.post(telegram.StepNew, telegram.FormatNew(s.snapshot.TFR, now), 0)
		if err != nil {
			return err
		}
		s.rootMsgID = id
		s.announced = true
		log.Info("announced TFR", "notam_id", s.notamID,
			"root_message_id", id, "pending", s.announcedWhilePending)
	}

	// --- 2. Wait for the start time ---------------------------------------
	// A TFR already in effect skips this entirely: there is no "now ACTIVE" to
	// announce for something that was active before we ever saw it, and the
	// "New TFR" message already said "In effect now".
	for workflow.Now(ctx).Before(s.snapshot.TFR.Start) {
		res, err := s.wait(s.snapshot.TFR.Start, syncCh, removedCh)
		if err != nil {
			return err
		}
		if res == waitDone {
			return nil
		}
		if res == waitTimer {
			break
		}
		// waitContinue: an amendment may have moved the start time, so re-test
		// the loop condition rather than assuming we are now active.
	}

	// Only report the transition if there was one to report. A TFR that was
	// already in effect when announced said "In effect now" in its root message.
	if s.announcedWhilePending && !s.posted(telegram.StepActive) &&
		s.snapshot.TFR.IsActiveAt(workflow.Now(ctx).UTC()) {
		text := telegram.FormatActive(s.snapshot.TFR)
		if _, err := s.post(telegram.StepActive, text, s.rootMsgID); err != nil {
			return err
		}
		log.Info("TFR became active", "notam_id", s.notamID)
	}

	// --- 3. Wait for the end, a modification, or a removal -----------------
	for {
		if s.syncCount >= continueAsNewAfterSyncs {
			log.Info("continuing as new", "notam_id", s.notamID, "sync_count", s.syncCount)
			return workflow.NewContinueAsNewError(ctx, activities.LifecycleWorkflowType, s.continueInput())
		}

		// A zero deadline means no timer at all: the permanent-TFR case, where
		// the workflow waits for a removal signal and nothing else.
		var deadline time.Time
		if s.snapshot.TFR.HasEnd() {
			deadline = *s.snapshot.TFR.End
		}

		res, err := s.wait(deadline, syncCh, removedCh)
		if err != nil {
			return err
		}
		switch res {
		case waitDone:
			return nil
		case waitContinue:
			continue
		}

		// waitTimer, and only waitTimer, reaches here. A permanent TFR never
		// does, because it never arms a timer.
		if !s.snapshot.TFR.HasEnd() {
			continue
		}
		text := telegram.FormatEnded(s.snapshot.TFR)
		if _, err := s.post(telegram.StepEnded, text, s.rootMsgID); err != nil {
			return err
		}
		log.Info("TFR ended", "notam_id", s.notamID)
		return nil
	}
}

// lifecycleState is all the durable state of one lifecycle workflow.
type lifecycleState struct {
	ctx  workflow.Context
	actx workflow.Context

	notamID   string
	snapshot  activities.TFRSnapshot
	rootMsgID int64
	announced bool
	// announcedWhilePending gates the "now ACTIVE" message: it exists only to
	// report a transition, so a TFR already in effect when announced never gets one.
	announcedWhilePending bool

	// syncCount resets on ContinueAsNew; it only gates when to restart.
	syncCount int
	// updateCount never resets: it numbers amendment idempotency keys.
	updateCount int

	// postedSteps maps a lifecycle step to the message id it produced. This is
	// the durable idempotency record: it is workflow state, so it survives
	// worker restarts and replays, and it guarantees a step is never published
	// twice no matter how many times its activity is retried.
	postedSteps map[string]int64
}

func (s *lifecycleState) posted(step telegram.Step) bool {
	_, ok := s.postedSteps[string(step)]
	return ok
}

// post publishes one step unless it has already been published.
func (s *lifecycleState) post(step telegram.Step, text string, replyTo int64) (int64, error) {
	if id, ok := s.postedSteps[string(step)]; ok {
		return id, nil
	}

	info := workflow.GetInfo(s.ctx)
	var out activities.PostMessageOutput
	err := workflow.ExecuteActivity(s.actx, activities.PostMessageName, activities.PostMessageInput{
		Text:    text,
		ReplyTo: replyTo,
		// Scoped to the workflow id, not the run id, so a ContinueAsNew does not
		// mint a new key for the same logical step.
		IdempotencyKey: info.WorkflowExecution.ID + ":" + string(step),
		DisablePreview: true,
	}).Get(s.ctx, &out)
	if err != nil {
		return 0, err
	}

	s.postedSteps[string(step)] = out.MessageID
	return out.MessageID, nil
}

// wait blocks until the deadline passes, a sync signal arrives, or a removal
// signal arrives, and handles whichever happened.
//
// A zero deadline arms no timer, so the wait is signal-only and can last
// indefinitely. That is exactly what a TFR with no end time needs.
func (s *lifecycleState) wait(
	deadline time.Time,
	syncCh, removedCh workflow.ReceiveChannel,
) (waitResult, error) {
	ctx := s.ctx
	log := workflow.GetLogger(ctx)

	if !deadline.IsZero() && !workflow.Now(ctx).Before(deadline) {
		// Deadline already in the past; no point arming a timer.
		return waitTimer, nil
	}

	sel := workflow.NewSelector(ctx)

	var (
		timerFired bool
		gotSync    bool
		gotRemoved bool
		removal    activities.RemovedSignal
		incoming   activities.TFRSnapshot
	)

	var cancelTimer workflow.CancelFunc
	if !deadline.IsZero() {
		timerCtx, cancel := workflow.WithCancel(ctx)
		cancelTimer = cancel
		timer := workflow.NewTimer(timerCtx, deadline.Sub(workflow.Now(ctx)))
		sel.AddFuture(timer, func(f workflow.Future) {
			// A cancelled timer resolves with an error; only a real expiry counts.
			if f.Get(timerCtx, nil) == nil {
				timerFired = true
			}
		})
	}

	sel.AddReceive(syncCh, func(c workflow.ReceiveChannel, _ bool) {
		c.Receive(ctx, &incoming)
		gotSync = true
	})
	sel.AddReceive(removedCh, func(c workflow.ReceiveChannel, _ bool) {
		c.Receive(ctx, &removal)
		gotRemoved = true
	})

	sel.Select(ctx)
	if cancelTimer != nil {
		// Release the timer so a modification does not leave a stale one armed.
		cancelTimer()
	}

	switch {
	case gotRemoved:
		// Removed from the FAA list. Past the scheduled end this is a late
		// tidy-up and reads as "ended"; before it, an early cancellation.
		step, text := telegram.StepCancelled, telegram.FormatCancelled(s.snapshot.TFR)
		if s.snapshot.TFR.HasEnd() && !workflow.Now(ctx).Before(*s.snapshot.TFR.End) {
			step, text = telegram.StepEnded, telegram.FormatEnded(s.snapshot.TFR)
		}
		if _, err := s.post(step, text, s.rootMsgID); err != nil {
			return waitDone, err
		}
		log.Info("TFR removed from FAA list",
			"notam_id", s.notamID, "reason", removal.Reason, "step", string(step))
		return waitDone, nil

	case gotSync:
		s.syncCount++
		if incoming.TFR == nil || incoming.Fingerprint == "" ||
			incoming.Fingerprint == s.snapshot.Fingerprint {
			// Same TFR, nothing to say. This is the common case: every poll
			// re-signals every matched TFR.
			return waitContinue, nil
		}

		changes := incoming.TFR.Changes(s.snapshot.TFR)
		s.snapshot = incoming

		// An amendment can move a TFR out of the region entirely. Say so and
		// stop tracking rather than reporting on airspace nobody asked about.
		stillInRegion, err := s.checkRegion()
		if err != nil {
			return waitDone, err
		}
		if !stillInRegion {
			text := telegram.FormatOutOfArea(incoming.TFR)
			if _, err := s.post(telegram.StepOutOfArea, text, s.rootMsgID); err != nil {
				return waitDone, err
			}
			log.Info("TFR no longer overlaps region", "notam_id", s.notamID)
			return waitDone, nil
		}

		// Each amendment gets its own message, numbered so that a TFR amended
		// repeatedly does not collapse into a single "updated" step. The counter
		// is carried across ContinueAsNew, so numbers are never reused.
		s.updateCount++
		step := telegram.Step(string(telegram.StepUpdated) + "-" + itoa(s.updateCount))
		if _, err := s.post(step, telegram.FormatUpdated(incoming.TFR, changes), s.rootMsgID); err != nil {
			return waitDone, err
		}
		log.Info("TFR updated", "notam_id", s.notamID, "changes", changes)
		return waitContinue, nil

	case timerFired:
		return waitTimer, nil

	default:
		// The selector resolved without any branch claiming it. Treat as a
		// spurious wakeup and wait again rather than falsely reporting an end.
		return waitContinue, nil
	}
}

// checkRegion re-tests the amended geometry against the configured region.
//
// This runs as an activity rather than inline even though the geometry test is
// pure. The region polygon is loaded from a file at worker start, so an operator
// editing REGION_GEOJSON_PATH and redeploying would change the answer; computing
// it inline would make a replay of an older history diverge. As an activity the
// result is recorded in history and replays exactly.
func (s *lifecycleState) checkRegion() (bool, error) {
	var out activities.CheckRegionOutput
	err := workflow.ExecuteActivity(s.actx, activities.CheckRegionName,
		activities.CheckRegionInput{TFR: s.snapshot.TFR}).Get(s.ctx, &out)
	if err != nil {
		return false, err
	}
	return out.Overlaps, nil
}

func (s *lifecycleState) continueInput() activities.LifecycleInput {
	return activities.LifecycleInput{
		NotamID:       s.notamID,
		Snapshot:      s.snapshot,
		RootMessageID: s.rootMsgID,
		PostedSteps:   copySteps(s.postedSteps),
		Announced:     s.announced,
		// Carried so a restart after the start time does not lose the fact that
		// there was once a transition still to report.
		AnnouncedWhilePending: s.announcedWhilePending,
		// Reset so the next run gets a fresh budget before its own restart.
		SyncCount: 0,
		// Carried, never reset: it namespaces amendment idempotency keys.
		UpdateCount: s.updateCount,
	}
}

// drainSyncs consumes any sync signals already queued without blocking.
func (s *lifecycleState) drainSyncs(syncCh workflow.ReceiveChannel) {
	for {
		var snap activities.TFRSnapshot
		if !syncCh.ReceiveAsync(&snap) {
			return
		}
		if snap.TFR != nil && snap.Fingerprint != "" && snap.Fingerprint != s.snapshot.Fingerprint {
			s.snapshot = snap
		}
	}
}

func (s *lifecycleState) query() (activities.LifecycleState, error) {
	return activities.LifecycleState{
		NotamID:       s.notamID,
		Fingerprint:   s.snapshot.Fingerprint,
		RootMessageID: s.rootMsgID,
		Announced:     s.announced,
		Active:        s.snapshot.TFR != nil && s.snapshot.TFR.IsActiveAt(workflow.Now(s.ctx).UTC()),
		PostedSteps:   copySteps(s.postedSteps),
		SyncCount:     s.syncCount,
	}, nil
}

func copySteps(in map[string]int64) map[string]int64 {
	out := make(map[string]int64, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// itoa avoids pulling strconv into workflow code for one call.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
