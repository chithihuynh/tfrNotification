package workflows

import (
	"time"

	"go.temporal.io/sdk/log"
	"go.temporal.io/sdk/workflow"

	"github.com/chithihuynh/tfrNotification/internal/activities"
	"github.com/chithihuynh/tfrNotification/internal/telegram"
)

type LifecycleInput struct {
	NotamID  string                 `json:"notam_id"`
	Snapshot activities.TFRSnapshot `json:"snapshot"`
}

// SignalRemoved is sent when the NOTAM has dropped out of the FAA list, meaning
// it was cancelled or has already ended. Signal names are wire format, exactly
// like activity names.
const SignalRemoved = "tfr-removed"

// SignalSync carries the latest known state of the TFR. Sent on every poll, so
// most arrivals are identical to what we already hold.
const SignalSync = "tfr-sync"

// RemovalInfo is the payload. Like an activity input it is serialised to JSON,
// so it needs tags
type RemovalInfo struct {
	Reason string `json:"reason"`
}

// lifecycleState is everything one lifecycle workflow needs to remember while
// it runs. It exits so wait() can reach the snapshot, the channels and the
// thread root without taking them all as parameters.
type lifecycleState struct {
	// Contexts. actx is ctx plus activity options
	ctx  workflow.Context
	actx workflow.Context

	log log.Logger

	notamID string

	// snapshot is the CURRENT view of the TFR. Replaced whenever a sync signal
	// brings an amendment - which is exactly why in.Snapshot is not enough.
	snapshot activities.TFRSnapshot2-

	// rootMsgId is the announcement's Telegram message id. Every follow-up
	// replies to it, so wait() needs it to thread what it posts.
	rootMessageID int64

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

func TFRLifecycleWorkflow(ctx workflow.Context, in LifecycleInput) error {
	s := &lifecycleState{
		ctx: ctx,
		actx: workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
			StartToCloseTimeout: 2 * time.Minute,
		}),
		log:       workflow.GetLogger(ctx),
		notamID:   in.NotamID,
		snapshot:  in.Snapshot,
		removedCh: workflow.GetSignalChannel(ctx, SignalRemoved),
		syncCh:    workflow.GetSignalChannel(ctx, SignalSync),
	}

	// Whichever wait receives the sigal decodes into this. Declared up here
	// because start wait need it.
	var removed RemovalInfo

	// --- 1. Announce -------------------------------------------------------
	now := workflow.Now(ctx).UTC()

	// Had the TFR not started yet at the moment we announced it? If so there is
	// a start transition still coming, which deserves its own message.
	//
	// This has to be captured HERE. After the sleep below, the clock is past the
	// start time and re-asking would always answer no.
	announcedBeforeStart := now.Before(in.Snapshot.TFR.Start)

	newInput := activities.PostMessageInput{
		Text: telegram.FormatNew(s.snapshot.TFR, now),
	}

	newFuture := workflow.ExecuteActivity(s.actx, "PostMessage", newInput)

	var newOut activities.PostMessageOutput
	err := newFuture.Get(ctx, &newOut)
	if err != nil {
		return err
	}

	// This first message is the thread root. Every follow-up replies to it
	s.rootMessageID = newOut.MessageID

	s.log.Info(
		"announced TFR",
		"notam_id", in.NotamID,
		"message_id", newOut.MessageID,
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
			cancelInput := activities.PostMessageInput{
				Text:    telegram.FormatCancelled(s.snapshot.TFR),
				ReplyTo: s.rootMessageID,
			}
			cancelFuture := workflow.ExecuteActivity(s.actx, "PostMessage", cancelInput)

			var cancelOut activities.PostMessageOutput
			err = cancelFuture.Get(ctx, &cancelOut)
			if err != nil {
				return err
			}

			s.log.Info("TFR cancelled before it started", "notam_id", in.NotamID, "reason", removed.Reason)
			return nil
		}

		// TFR start time reached
		// Ex: Football game TFR announced a 2 days before.
		//   Now 2 days after it is active
		if reachedStart {
			activeInput := activities.PostMessageInput{
				Text:    telegram.FormatActive(s.snapshot.TFR),
				ReplyTo: s.rootMessageID,
			}
			activeFuture := workflow.ExecuteActivity(s.actx, "PostMessage", activeInput)

			var activeOut activities.PostMessageOutput
			err = activeFuture.Get(ctx, &activeOut)
			if err != nil {
				return err
			}

			s.log.Info("TFR became active", "notam_id", in.NotamID, "message_id", activeOut.MessageID, "reply_to", s.rootMessageID)
		}

	}

	// --- 3. Wait for the end, an amendment, or a cancellation -------------
	for {
		// Recompute from the CURRENT snapshot on every pass. This one line is
		// what makes an amendment take effect: a zero deadline means "arm no
		// timer", a real one means "arm a timer from this moment".
		var deadline time.Time
		tfr := s.snapshot.TFR // re-read every pass, shadowing the outer one #TODO: I really still dont understand how this s is updated here. It looks like we are just looking at the same declared s.
		if tfr.HasEnd() {
			deadline = *tfr.End
		}

		result, err := s.wait(deadline)
		if err != nil {
			return err
		}

		switch result {
		case waitDone:
			// wait() already posted the closing message.
			return nil
		case waitContinue:
			// An amendment was handled. Go round again and re-arm from it.
			continue
		}

		// --- 4. Only waitTimer reaches here: the TFR expired --------------
		endedInput := activities.PostMessageInput{
			Text:    telegram.FormatEnded(tfr),
			ReplyTo: s.rootMessageID,
		}

		endedFuture := workflow.ExecuteActivity(s.actx, "PostMessage", endedInput)

		var endedOut activities.PostMessageOutput

		err = endedFuture.Get(s.ctx, &endedOut)
		if err != nil {
			return err
		}

		s.log.Info("TFR reached its end time",
			"notam_id", s.notamID,
			"message_id", endedOut.MessageID)

		return nil

	}

}

// Helper functions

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
	var removed RemovalInfo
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
		cancelInput := activities.PostMessageInput{
			Text:    telegram.FormatCancelled(s.snapshot.TFR),
			ReplyTo: s.rootMessageID,
		}
		cancelFuture := workflow.ExecuteActivity(s.actx, "PostMessage", cancelInput)

		var cancelOut activities.PostMessageOutput

		if err := cancelFuture.Get(s.ctx, &cancelOut); err != nil {
			return waitDone, err
		}

		s.log.Info("TFR removed from the FAA list",
			"notam_id", s.notamID,
			"reason", removed.Reason,
			"message_id", cancelOut.MessageID)

		return waitDone, nil
	case gotSync:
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

		s.snapshot = incoming

		updatedInput := activities.PostMessageInput{
			Text:    telegram.FormatUpdated(s.snapshot.TFR, changes),
			ReplyTo: s.rootMessageID,
		}
		updatedFuture := workflow.ExecuteActivity(s.actx, "PostMessage", updatedInput)

		var updatedOut activities.PostMessageOutput

		if err := updatedFuture.Get(s.ctx, &updatedOut); err != nil {
			return waitContinue, err
		}

		s.log.Info("TFR amended",
			"notam_id", s.notamID,
			"changes", changes,
			"message_id", updatedOut.MessageID) // #TODO: WHy doesnt PostMessageInput have a MessageID like PostMessageOutput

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
