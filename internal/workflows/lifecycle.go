package workflows

import (
	"fmt"
	"time"

	"go.temporal.io/sdk/log"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"github.com/chithihuynh/tfrNotification/internal/activities"
	"github.com/chithihuynh/tfrNotification/internal/faa"
	"github.com/chithihuynh/tfrNotification/internal/telegram"
)

// lifecycleState is everything one lifecycle workflow needs to remember while
// it runs. It exits so wait() can reach the snapshot, the channels and the
// thread root without taking them all as parameters.
type lifecycleState struct {
	// Contexts. actx is ctx plus activity options
	ctx  workflow.Context
	actx workflow.Context

	log log.Logger

	notamID string

	// workflowID is this execution's Temporal workflow id. It scopes
	// idempotency keys, because the Telegram client's dedupe map is shared by
	// every lifecycle workflow running in the worker — an unscoped key such as
	// "ended" would collide across TFRs.
	workflowID string

	// snapshot is the CURRENT view of the TFR. Replaced whenever a sync signal
	// brings an amendment - which is exactly why in.Snapshot is not enough.
	snapshot activities.TFRSnapshot

	// rootMsgId is the announcement's Telegram message id. Every follow-up
	// replies to it, so wait() needs it to thread what it posts.
	rootMessageID int64

	// postedSteps maps a post key to the Telegram message id that key produced.
	//
	// This is the durable half of the idempotency story. It is ordinary Go
	// memory, but every entry was written from an activity result that is
	// recorded in workflow history — so a replay walks the same path and
	// rebuilds the identical map. A step that was posted in a previous worker's
	// lifetime is still known to be posted after a restart.
	postedSteps map[string]int64

	// amendments counts the sync signals that carried a genuine change. It
	// qualifies StepUpdated's post key so that each amendment is a distinct
	// message - including one that reverts the TFR to a state it held before,
	// which a content hash could not distinguish from the earlier message.
	amendments int

	// syncCount is how many sync signals THIS RUN has received. It measures
	// the notebook, not the wildfire: it decides when this run's history is
	// long enough to hand over, so every new run must start it at zero.
	//
	// Deliberately NOT carried by ContinueAsNew, unlike amendments just above.
	// Both are ints that only go up. They belong in different buckets because
	// of what they mean, not how they look.
	syncCount int

	// The signal mailboxes, fetched once at startup.
	removedCh workflow.ReceiveChannel
	syncCh    workflow.ReceiveChannel
}

// waitResult is the outcome of one wait, from the CALLER's point of view.
type waitResult int

const (
	// burn 0
	_ waitResult = iota
	// waitTimer: the deadline arrived. the caller should post ENDED.
	waitTimer
	// waitContinue: something was handled; loop and wait again
	waitContinue
	// waitDone: the workflow has said its last word. The caller should return
	waitDone
)

// continueAsNewAfterSyncs is how many sync signals one run may receive before
// it hands over to a fresh run with ContinueAsNew.
//
// It counts syncs rather than time, because syncs are what fill the history:
// every poll sends one to every tracked TFR whether or not anything changed.
// An unchanged sync costs about 4 events (signal received, workflow task
// scheduled, started, completed), or about 6 when an end-time timer has to be
// cancelled and re-armed. So 500 syncs is roughly 2,000-3,000 events: well
// under the server's 10,240-event warning and far from its 51,200 limit. At
// the 5-minute poll floor, that is one hand-over every 1.7 days or so.
//
// It is not the only trigger. The server's own suggestion also counts,
// because the server measures history in bytes, which a count of signals
// cannot see.
const continueAsNewAfterSyncs = 500

func TFRLifecycleWorkflow(ctx workflow.Context, in activities.LifecycleInput) error {
	s := &lifecycleState{
		ctx: ctx,
		actx: workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
			StartToCloseTimeout: 2 * time.Minute,
		}),
		log:         workflow.GetLogger(ctx),
		notamID:     in.NotamID,
		workflowID:  workflow.GetInfo(ctx).WorkflowExecution.ID,
		snapshot:    in.Snapshot,
		postedSteps: make(map[string]int64),
		removedCh:   workflow.GetSignalChannel(ctx, activities.SignalRemoved),
		syncCh:      workflow.GetSignalChannel(ctx, activities.SignalSync),
	}

	// --- 0. A continued run picks up where the last one left off ----------
	//
	// ContinueAsNew calls this function again from the top. A filled-in
	// Continued means the announcement and the start are already behind us:
	// restore the story so far and go straight back to waiting.
	if in.Continued != nil {
		// Step 1: the thread root, so follow-ups still reply to the
		// announcement.
		s.rootMessageID = in.Continued.RootMessageID

		// Step 2: the amendment counter. It must arrive together with
		// postedSteps below, or the next update reuses an old key and is
		// silently dropped (the camera that restarts at IMG_0001).
		s.amendments = in.Continued.Amendments

		// Step 3: the record of what has been sent. Copied INTO the map the
		// constructor already made, rather than adopting the decoded one: if
		// the note's posted_steps was missing or null, the decoded map is nil,
		// and post() writing to a nil map would panic. Ranging over a nil map
		// is safe and simply does nothing.
		for key, messageID := range in.Continued.PostedSteps {
			s.postedSteps[key] = messageID
		}

		// Step 4: one line in the log, so a live run shows the hand-over.
		s.log.Info("continued from a previous run",
			"notam_id", s.notamID,
			"root_message_id", s.rootMessageID,
			"amendments", s.amendments,
			"posted_steps", len(s.postedSteps))

		// Step 5: straight to step 3. Steps 1 and 2 never run again.
		return s.track()
	}

	// Whichever wait receives the sigal decodes into this. Declared up here
	// because start wait need it.
	var removed activities.RemovalInfo

	// --- 1. Announce -------------------------------------------------------
	now := workflow.Now(ctx).UTC()

	// Had the TFR not started yet at the moment we announced it? If so there is
	// a start transition still coming, which deserves its own message.
	//
	// This has to be captured HERE. After the sleep below, the clock is past the
	// start time and re-asking would always answer no.
	announcedBeforeStart := now.Before(in.Snapshot.TFR.Start)

	// rootMessageID is still zero here, so post sends this one unthreaded.
	newID, err := s.post(telegram.StepNew, telegram.FormatNew(s.snapshot.TFR, now))
	if err != nil {
		return err
	}

	// This first message is the thread root. Every follow-up replies to it
	s.rootMessageID = newID

	s.log.Info(
		"announced TFR",
		"notam_id", in.NotamID,
		"message_id", newID,
		"before_start", announcedBeforeStart)

	// --- 2. Wait for the start time, then say it is active -----------------

	if announcedBeforeStart {
		untilStart := s.snapshot.TFR.Start.Sub(workflow.Now(ctx))

		s.log.Info("waiting for the TFR to start", "duration", untilStart)

		startCtx, cancelStart := workflow.WithCancel(ctx)
		startTimer := workflow.NewTimer(startCtx, untilStart)

		var reachedStart bool
		var removedWhileWaiting bool

		startSel := workflow.NewSelector(ctx)
		// The selector hands back the future this branch is watching. f == startTimer.
		startSel.AddFuture(startTimer, func(f workflow.Future) { // f is startTimer
			if f.Get(startCtx, nil) == nil {
				reachedStart = true
			}
		})

		startSel.AddReceive(s.removedCh, func(c workflow.ReceiveChannel, _ bool) {
			c.Receive(ctx, &removed)
			removedWhileWaiting = true
		})

		// This is the wait. Nothing else is needed.
		startSel.Select(ctx)
		cancelStart()

		// TFR cancelled before start time reached
		// Ex: Football game cancelled
		if removedWhileWaiting {
			// Cancelled before it ever started. Post and stop - there is no
			// ACTIVE message and no end to wait for.
			if _, err := s.post(telegram.StepCancelled,
				telegram.FormatCancelled(s.snapshot.TFR)); err != nil {
				return err
			}

			s.log.Info("TFR cancelled before it started", "notam_id", in.NotamID, "reason", removed.Reason)
			return nil
		}

		// TFR start time reached
		// Ex: Football game TFR announced a 2 days before.
		//   Now 2 days after it is active
		if reachedStart {
			activeID, err := s.post(telegram.StepActive,
				telegram.FormatActive(s.snapshot.TFR))
			if err != nil {
				return err
			}

			s.log.Info("TFR became active", "notam_id", in.NotamID, "message_id", activeID, "reply_to", s.rootMessageID)
		}

	}

	// --- 3. Wait for the end, an amendment, or a cancellation -------------
	return s.track()

}

// track is step 3 of the lifecycle: wait for the end, an amendment or a
// removal, and say the last word when one of them finishes the TFR.
//
// It is its own method because there are now two ways in:
//
//   - A first run arrives here after announcing and waiting for the start.
//   - A continued run, started by ContinueAsNew, comes straight here. Runs only
//     ever continue from inside this loop, so this is always where the new one
//     picks up.
//
// It returns nil when the workflow has finished, the error from a failed
// post, or a ContinueAsNewError when this run hands over to a fresh one.
func (s *lifecycleState) track() error {
	for {
		// Step 0: hand over to a fresh run if this one's history is long
		// enough. Asked here, at the top of the loop, because this is the one
		// quiet point (no post in flight, no timer armed), and it is exactly
		// where a continued run picks up.
		if s.readyToContinue() {
			return s.continueAsNew()
		}

		// Recompute from the CURRENT snapshot on every pass. This one line is
		// what makes an amendment take effect: a zero deadline means "arm no
		// timer", a real one means "arm a timer from this moment".
		var deadline time.Time
		tfr := s.snapshot.TFR
		if tfr.HasEnd() {
			deadline = *tfr.End
		}

		// Step 1: block until the deadline, a removal, or a sync signal.
		result, err := s.wait(deadline)
		if err != nil {
			return err
		}

		// Step 2: decide what the wait's outcome means for this loop.
		switch result {
		case waitDone:
			// wait() already posted the closing message.
			return nil
		case waitContinue:
			// An amendment was handled, or a sync said nothing new. Go round
			// again and re-arm from the current snapshot.
			continue
		}

		// Step 3: only waitTimer reaches here, so the TFR has expired.
		endedID, err := s.post(telegram.StepEnded, telegram.FormatEnded(tfr))
		if err != nil {
			return err
		}

		s.log.Info("TFR reached its end time",
			"notam_id", s.notamID,
			"message_id", endedID)

		return nil
	}
}

// readyToContinue reports whether this run should hand over to a fresh one
// now. Both questions must be answered yes:
//
//  1. Is the notebook thick enough? Either this run has received
//     continueAsNewAfterSyncs sync signals, or the server suggests it. The
//     server's hint matters because it measures history in bytes, and every
//     sync carries a whole TFR snapshot.
//
//  2. Is the doormat empty? A signal that has arrived but not been read is
//     lost when the run ends: it stays behind in this run's history. So with
//     anything waiting, the answer is "not yet". The caller goes round once
//     more, wait() handles the signal straight away, and we ask again.
//
// Every input is replay-safe. syncCount is rebuilt from the signals in
// history. The server's hint is read from the WorkflowTaskStarted event. The
// mailbox lengths depend only on which signals history says have arrived.
func (s *lifecycleState) readyToContinue() bool {
	// Question 1: is the notebook thick enough?
	reachedLimit := s.syncCount >= continueAsNewAfterSyncs
	serverSuggests := workflow.GetInfo(s.ctx).GetContinueAsNewSuggested()

	if !reachedLimit && !serverSuggests {
		return false
	}

	// Question 2: is the doormat empty?
	waitingSyncs := s.syncCh.Len()
	waitingRemovals := s.removedCh.Len()

	if waitingSyncs > 0 || waitingRemovals > 0 {
		s.log.Info("ready to continue, but signals are waiting; handling them first",
			"notam_id", s.notamID,
			"waiting_syncs", waitingSyncs,
			"waiting_removals", waitingRemovals)
		return false
	}

	return true
}

// continueAsNew ends this run and starts a fresh one under the same workflow
// id, with the TFR's story so far as the new run's input.
//
// The note is built from the CURRENT state, never from this run's own input:
// the snapshot may have been amended since this run started, and postedSteps
// and amendments have grown. Anything about the notebook rather than the
// wildfire, above all syncCount, is left off so that it resets.
//
// Returning the error is the hand-over. Temporal records it as this run's
// ending, then starts the next run with the note.
func (s *lifecycleState) continueAsNew() error {
	// Step 1: write the note: page one of the new notebook.
	note := activities.LifecycleInput{
		NotamID: s.notamID,

		// The CURRENT snapshot, with every amendment applied. Passing the
		// snapshot this run started with would roll the TFR back.
		Snapshot: s.snapshot,

		// Filled in, so the new run takes the continued-run branch at the
		// top of TFRLifecycleWorkflow and goes straight to track().
		Continued: &activities.ContinuedState{
			RootMessageID: s.rootMessageID,
			PostedSteps:   s.postedSteps,
			Amendments:    s.amendments, // travels WITH PostedSteps
		},
	}

	// Step 2: one line in the log, so a live run shows why it handed over.
	s.log.Info("continuing as new",
		"notam_id", s.notamID,
		"syncs_this_run", s.syncCount,
		"history_length", workflow.GetInfo(s.ctx).GetCurrentHistoryLength(),
		"amendments", s.amendments,
		"posted_steps", len(s.postedSteps))

	// Step 3: hand over. The workflow type is the registered NAME, the same
	// wire-format string the poller starts it with, rather than the Go
	// function, so both kinds of run are unmistakably the same workflow type.
	return workflow.NewContinueAsNewError(s.ctx,
		activities.LifecycleWorkflowType, note)
}

// Helper functions

// post sends one lifecycle message and returns its Telegram message id.
//
// Every follow-up threads under the announcement, and rootMessageID is zero
// until the announcement itself completes — so passing it unconditionally
// gives an unthreaded post for the announcement and a threaded one for
// everything after, with no decision at the call site.
//
// step names the message. It does not affect what is sent; it is there so a
// failure says which message failed.
func (s *lifecycleState) post(step telegram.Step, text string) (int64, error) {
	key := s.postKey(step)

	// Already sent in this workflow's life — possibly in a previous worker's
	// life, since history replays into this map. Hand back the original id so
	// threading still works, and do not call the activity at all.
	if id, ok := s.postedSteps[key]; ok {
		s.log.Debug("step already posted; skipping",
			"notam_id", s.notamID,
			"key", key,
			"message_id", id)
		return id, nil
	}

	in := activities.PostMessageInput{
		Text:    text,
		ReplyTo: s.rootMessageID,

		// Scoped by workflow id, because the client's dedupe map is shared by
		// every lifecycle workflow in this worker. A bare "ended" would make
		// one TFR's ending suppress every other TFR's.
		IdempotencyKey: s.workflowID + ":" + key,
	}

	future := workflow.ExecuteActivity(s.actx, "PostMessage", in)

	var out activities.PostMessageOutput
	if err := future.Get(s.ctx, &out); err != nil {
		return 0, fmt.Errorf("post %s: %w", step, err)
	}

	// Record only after the activity has definitely succeeded. Recording
	// before would suppress a retry of a post that never landed.
	s.postedSteps[key] = out.MessageID

	return out.MessageID, nil
}

// postKey is the identity of a message, used both to remember what has been
// sent and as the activity's idempotency key.
//
// Most steps occur at most once per TFR, so the step name alone identifies
// them. StepUpdated is the exception: the FAA may amend a TFR repeatedly and
// every amendment deserves its own message, so it is qualified by how many
// amendments have been seen.
//
// A count rather than the content fingerprint, because an amendment that
// reverts the TFR to an earlier state would reuse that state's key and the
// message would be silently dropped.
//
// Callers must therefore increment s.amendments BEFORE posting an update, or
// two consecutive amendments share a key and the second is dropped.
func (s *lifecycleState) postKey(step telegram.Step) string {
	if step == telegram.StepUpdated {
		return fmt.Sprintf("%s:%d", step, s.amendments)
	}
	return string(step)
}

// wait blocks until one of three things happens: the deadline arrives, the TFR
// is removed from the FAA list, or an amendment comes in.
//
// A zero deadline arms no timer at all, so the wait becomes signal-only and can
// last indefinately. That is the permanent-TFR case.
//
// It handles the removal and amendment cases itself, because it is the thing
// holding the payload. The caller handles the timer case.
func (s *lifecycleState) wait(deadline time.Time) (waitResult, error) {
	// A cancellable context just for the timer, so it can be released rather
	// than left armed. Fresh on every call.
	timerCtx, cancelTimer := workflow.WithCancel(s.ctx)
	defer cancelTimer()

	sel := workflow.NewSelector(s.ctx)

	// Fresh on every call. This is what stops one pass leaking into the next.
	var timerFired bool
	var gotRemoved bool
	var gotSync bool
	var removed activities.RemovalInfo
	var incoming activities.TFRSnapshot

	// --- branch 1: the deadline, if there is one -------------------------
	if !deadline.IsZero() { // #NOTE: deadline.IsZero replaced tfr.HasEnd(). Decision now moved to the caller, which computes the deadline from the current snapshot each pass. `wait` just honours wahtever its handed
		untilDeadline := deadline.Sub(workflow.Now(s.ctx))

		s.log.Info("waiting for the TFR to end",
			"notam_id", s.notamID,
			"duration", untilDeadline)

		timer := workflow.NewTimer(timerCtx, untilDeadline)

		sel.AddFuture(timer, func(f workflow.Future) {
			// A cancelled timer resolves too, with an error. Only nil means
			// the deadline genuinely arrived.
			if f.Get(timerCtx, nil) == nil {
				timerFired = true
			}
		})
	} else {
		s.log.Info("TFR has no end time; waiting for a signal only",
			"notam_id", s.notamID)
	}

	// --- branch 2: removed from the FAA list ------------------------------
	sel.AddReceive(s.removedCh, func(c workflow.ReceiveChannel, _ bool) {
		c.Receive(s.ctx, &removed)
		gotRemoved = true
	})

	// --- branch 3: an amendment, or just the poller saying hello ----------
	sel.AddReceive(s.syncCh, func(c workflow.ReceiveChannel, _ bool) {
		c.Receive(s.ctx, &incoming)
		gotSync = true
	})

	//  Blocks until exactly one branch fires. Could be weeks (for no end time).
	sel.Select(s.ctx)
	cancelTimer()

	switch {
	case gotRemoved:
		cancelID, err := s.post(telegram.StepCancelled,
			telegram.FormatCancelled(s.snapshot.TFR))
		if err != nil {
			return waitDone, err
		}

		s.log.Info("TFR removed from the FAA list",
			"notam_id", s.notamID,
			"reason", removed.Reason,
			"message_id", cancelID)

		return waitDone, nil
	case gotSync:
		// Count every sync, changed or not. The unchanged ones are the ones
		// that pile up in history, so they must count toward the hand-over.
		s.syncCount++

		// Everypoll signals every matching TFR, so most arrivals say nothing
		// new. The fingerprint makes that a string compare instead of walking
		// nested geometry.
		if incoming.TFR == nil || // #TODO: How is this incoming.TFR different form s.snapshot.TFR??How are the fingerprints different
			incoming.FingerPrint == "" ||
			incoming.FingerPrint == s.snapshot.FingerPrint {
			s.log.Debug("sync carries no change", "notam_id", s.notamID)
			return waitContinue, nil
		}

		// A real amendment. Work out what changed BEFORE replacing the
		// snapshot, because Changes compares against the previous one.

		// #NOTE: changes is computed before s.snapshot = incoming. Changes(prev) diffs against the old TFR. Swap those two lines and it would diff the new TFR against itself and report nothing changed.
		changes := incoming.TFR.Changes(s.snapshot.TFR)

		// The amendment may have moved the TFR away from us. Ask BEFORE
		// announcing a change, so a departure reads as one message rather than
		// "it changed" followed by "it is gone".
		//
		// Below the fingerprint guard on purpose: every poll signals every
		// matching TFR, so asking above it would buy an activity round-trip
		// per TFR per poll forever.
		inRegion, err := s.stillInRegion(incoming.TFR)
		if err != nil {
			// No answer available. Keep tracking: the one unrecoverable
			// mistake is going silent on a restriction that is still there.
			// The next amendment re-asks.
			s.log.Error("region re-check failed; continuing to track",
				"notam_id", s.notamID, "error", err)
			inRegion = true
		}

		if !inRegion {
			outID, err := s.post(telegram.StepOutOfArea,
				telegram.FormatOutOfArea(incoming.TFR, changes))
			if err != nil {
				return waitDone, err
			}

			s.log.Info("TFR amended out of the region; stopping",
				"notam_id", s.notamID,
				"message_id", outID)

			return waitDone, nil
		}

		s.snapshot = incoming
		s.amendments++

		updatedID, err := s.post(telegram.StepUpdated,
			telegram.FormatUpdated(s.snapshot.TFR, changes))
		if err != nil {
			return waitContinue, err
		}

		s.log.Info("TFR amended",
			"notam_id", s.notamID,
			"changes", changes,
			"message_id", updatedID)

		return waitContinue, nil

	case timerFired:
		return waitTimer, nil

	default:
		// Select returned outwith a branch claiming it, which normally means
		// the workflow itself was cancelled. Wait again rather than falsely
		// reporting an end.
		s.log.Warn("selector resolved with no branch", "notam_id", s.notamID)
		return waitContinue, nil
	}

}

// Helper functions
// ----------------
// stillInRegion asks whether a TFR's current shapes overlap the configured
// region.
//
// It is an activity call rather than a direct region.OverlapsTFR, even though
// the geometry test is a pure function. The polygon is loaded from a GeoJSON
// file at worker start, so it is worker-local state that a redeploy can change.
// Answering inline would let a replay compute a different answer than the
// original execution and take a branch history says it did not take.
//
// Going through an activity records the ANSWER in history, so every replay
// reads the same boolean no matter which polygon the current worker holds.
func (s *lifecycleState) stillInRegion(tfr *faa.TFR) (bool, error) {
	// A bounded retry, deliberately unlike s.actx.
	//
	// A post is worth retrying indefinitely: Telegram may be down for an hour
	// and the message still matters when it comes back. A region check is not.
	// It is a pure computation over data already in hand, so a failure means a
	// missing registration, a nil TFR, or a bug in the geometry — none of which
	// heal by waiting. Unlimited retries would turn a bug into a permanently
	// wedged workflow instead of a logged warning and a TFR still tracked.
	//
	// Three attempts still covers the one genuinely transient case: a worker
	// that died mid-attempt and never reported in.
	rctx := workflow.WithActivityOptions(s.ctx, workflow.ActivityOptions{
		StartToCloseTimeout:    30 * time.Second,
		ScheduleToCloseTimeout: 2 * time.Minute,
		RetryPolicy: &temporal.RetryPolicy{
			MaximumAttempts: 3,
		},
	})

	in := activities.CheckRegionInput{TFR: tfr}

	future := workflow.ExecuteActivity(rctx, activities.CheckRegionName, in)

	var out activities.CheckRegionOutput
	if err := future.Get(s.ctx, &out); err != nil {
		return false, fmt.Errorf("check region: %w", err)
	}

	s.log.Info("region re-check",
		"notam_id", s.notamID,
		"in_region", out.InRegion,
		"reason", out.Reason)

	return out.InRegion, nil
}
