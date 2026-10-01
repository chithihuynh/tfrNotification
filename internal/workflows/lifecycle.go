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
	// channel exits we cannot miss one.
	removedCh := workflow.GetSignalChannel(ctx, SignalRemoved)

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
		untilStart := in.Snapshot.TFR.Start.Sub(workflow.Now(ctx))

		log.Info(
			"sleeping until the TFR starts",
			"duration", untilStart)

		err = workflow.Sleep(ctx, untilStart)
		if err != nil {
			return err
		}

		activeText := telegram.FormatActive(in.Snapshot.TFR)
		activeInput := activities.PostMessageInput{
			Text:    activeText,
			ReplyTo: rootMessageID, // thread under the annoucement
		}
		activeFuture := workflow.ExecuteActivity(actx, "PostMessage", activeInput)

		var activeOut activities.PostMessageOutput
		err = activeFuture.Get(ctx, &activeOut)
		if err != nil {
			return err
		}

		log.Info(
			"TFR became active",
			"notam_id", in.NotamID,
			"message_id", activeOut.MessageID,
			"replay_to", newOut.MessageID)
	}

	// --- 3. Wait for the end, or for a cancellation ------------------------

	// A cancellable context jsut for the timer, so it can be released
	// aftewards rather than left armed.
	timerCtx, cancelTimer := workflow.WithCancel(ctx)
	defer cancelTimer()

	// Flag the callbacks below set. Select itself does not tell you which
	// branch ran, so the callbacks have to record it.
	var timerFired bool
	var gotRenived bool
	var removed RemovedSignal

	// Only arm a timer if the TFR actually has end time. A wildfire filed
	// "until further notice" has End == nil, so it waits on the signal alone
	// and stays open for as longa s the fire burns.
	//

	return nil
}
