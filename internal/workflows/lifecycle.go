package workflows

import (
	"time"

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

// RemovedSignal is the payload. Like an activity input it is serialised to JSON,
// so it needs tags
type RemovedSignal struct {
	Reason string `json:"reason"`
}

func TFRLifecycleWorkflow(ctx workflow.Context, in LifecycleInput) error {
	log := workflow.GetLogger(ctx)
	tfr := in.Snapshot.TFR

	actx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
	})

	// Get the signal channel BEFORE anything else. A signal that arrives while
	// we are still posting is buffered on this channel, so as long as the
	// channel exists we cannot miss one.
	removedCh := workflow.GetSignalChannel(ctx, SignalRemoved)

	// Whichever wait receives the sigal decodes into this. Declared up here
	// because both the start wait and the end wait need it.
	var removed RemovedSignal

	// --- 1. Announce -------------------------------------------------------
	now := workflow.Now(ctx).UTC()

	// Had the TFR not started yet at the moment we announced it? If so there is
	// a start transition still coming, which deserves its own message.
	//
	// This has to be captured HERE. After the sleep below, the clock is past the
	// start time and re-asking would always answer no.
	announcedBeforeStart := now.Before(in.Snapshot.TFR.Start)

	newInput := activities.PostMessageInput{
		Text: telegram.FormatNew(tfr, now),
	}

	newFuture := workflow.ExecuteActivity(actx, "PostMessage", newInput)

	var newOut activities.PostMessageOutput
	err := newFuture.Get(ctx, &newOut)
	if err != nil {
		return err
	}

	// This first message is the thread root. Every follow-up replies to it
	rootMessageID := newOut.MessageID

	log.Info(
		"announced TFR",
		"notam_id", in.NotamID,
		"message_id", newOut.MessageID,
		"before_start", announcedBeforeStart)

	// --- 2. Wait for the start time, then say it is active -----------------

	if announcedBeforeStart {
		untilStart := tfr.Start.Sub(workflow.Now(ctx))

		log.Info("waiting for the TFR to start", "duration", untilStart)

		startCtx, cancelStart := workflow.WithCancel(ctx)
		startTimer := workflow.NewTimer(startCtx, untilStart)

		var reachedStart bool
		var removedWhileWaiting bool

		startSel := workflow.NewSelector(ctx)
		startSel.AddFuture(startTimer, func(f workflow.Future) {
			if f.Get(startCtx, nil) == nil {
				reachedStart = true
			}
		})

		startSel.AddReceive(removedCh, func(c workflow.ReceiveChannel, _ bool) {
			c.Receive(ctx, &removed)
			removedWhileWaiting = true
		})

		// This is the wait. Nothing else is needed.
		startSel.Select(ctx)
		cancelStart()

		if removedWhileWaiting {
			// Cancelled before it ever started. Post and stop - there is no
			// ACTIVE message and no end to wait for.
			cancelInput := activities.PostMessageInput{
				Text:    telegram.FormatCancelled(tfr),
				ReplyTo: rootMessageID,
			}
			cancelFuture := workflow.ExecuteActivity(actx, "PostMessage", cancelInput)

			var cancelOut activities.PostMessageOutput
			err = cancelFuture.Get(ctx, &cancelOut)
			if err != nil {
				return err
			}

			log.Info("TFR cancelled before it started", "notam_id", in.NotamID, "reason", removed.Reason)
			return nil
		}

		if reachedStart {
			activeInput := activities.PostMessageInput{
				Text:    telegram.FormatActive(tfr),
				ReplyTo: rootMessageID,
			}
			activeFuture := workflow.ExecuteActivity(actx, "PostMessage", activeInput)

			var activeOut activities.PostMessageOutput
			err = activeFuture.Get(ctx, &activeOut)
			if err != nil {
				return err
			}

			log.Info("TFR became active", "notam_id", in.NotamID, "message_id", activeOut.MessageID, "reply_to", rootMessageID)
		}

		// log.Info(
		// 	"sleeping until the TFR starts",
		// 	"duration", untilStart)

		// err = workflow.Sleep(ctx, untilStart)
		// if err != nil {
		// 	return err
		// }

		// activeText := telegram.FormatActive(in.Snapshot.TFR)
		// activeInput := activities.PostMessageInput{
		// 	Text:    activeText,
		// 	ReplyTo: rootMessageID, // thread under the annoucement
		// }
		// activeFuture := workflow.ExecuteActivity(actx, "PostMessage", activeInput)

		// var activeOut activities.PostMessageOutput
		// err = activeFuture.Get(ctx, &activeOut)
		// if err != nil {
		// 	return err
		// }

		// log.Info(
		// 	"TFR became active",
		// 	"notam_id", in.NotamID,
		// 	"message_id", activeOut.MessageID,
		// 	"reply_to", newOut.MessageID)

	}

	// --- 3. Wait for the end, or for a cancellation ------------------------

	// A cancellable context just for the timer, so it can be released
	// afterwards rather than left armed.
	timerCtx, cancelTimer := workflow.WithCancel(ctx)
	defer cancelTimer()

	sel := workflow.NewSelector(ctx)

	// Flag the callbacks below set. Select itself does not tell you which
	// branch ran, so the callbacks have to record it.
	var timerFired bool
	var gotRemoved bool

	// Only arm a timer if the TFR actually has end time. A wildfire filed
	// "until further notice" has End == nil, so it waits on the signal alone
	// and stays open for as long as the fire burns.
	if tfr.HasEnd() {
		untilEnd := tfr.End.Sub(workflow.Now(ctx))

		log.Info("waiting for the TFR to end", "duration", untilEnd)

		// Like ExecuteActivity, NewTimer returns a Future immediately
		timer := workflow.NewTimer(timerCtx, untilEnd)

		sel.AddFuture(timer, func(f workflow.Future) {
			// Careful: CANCELLING a timer also resolves its future, with an
			// error. Only a nil error means the deadline genuienly arrived.
			if f.Get(timerCtx, nil) == nil {
				timerFired = true
			}
		})
	} else {
		log.Info("TFR has no end time; waiting for removal only", "notam_id", in.NotamID)
	}

	sel.AddReceive(removedCh, func(c workflow.ReceiveChannel, _ bool) {
		c.Receive(ctx, &removed)
		gotRemoved = true
	})

	// Blocks until exactly one branch fires. Its callback runs, then Select
	// returns. The other branch does not run. This wait can be weeks.
	sel.Select(ctx) //[???] What values can this be? Like what are the channels that can be selected here? End time or cancellled?

	// Release the timer so it does not stay armed in history.
	cancelTimer()

	// --- 4. Say how it finished --------------------------------------------

	var closingText string

	switch {
	case gotRemoved:
		closingText = telegram.FormatCancelled(tfr)
		log.Info("TFR removed from the FAA list",
			"notam_id", in.NotamID,
			"reason", removed.Reason)

	case timerFired:
		closingText = telegram.FormatEnded(tfr)
		log.Info("TFR reached its end time", "notam_id", in.NotamID)

	default:
		// Select returned without either branch claiming it, which normally
		// means the workflow itself was cancelled.
		log.Warn("selector resolved with no branch", "notam_id", in.NotamID)
		closingText = telegram.FormatEnded(tfr)
	}

	closingInput := activities.PostMessageInput{
		Text:    closingText,
		ReplyTo: rootMessageID,
	}

	closingFuture := workflow.ExecuteActivity(actx, "PostMessage", closingInput)

	var closingOut activities.PostMessageOutput

	err = closingFuture.Get(ctx, &closingOut)
	if err != nil {
		return err
	}

	log.Info("TFR lifecycle completed",
		"notam_id", in.NotamID,
		"message_id", closingOut.MessageID)

	return nil

}
