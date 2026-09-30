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

func TFRLifecycleWorkflow(ctx workflow.Context, in LifecycleInput) error {
	log := workflow.GetLogger(ctx)
	actx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
	})

	now := workflow.Now(ctx).UTC()
	announcedWhilePending := now.Before(in.Snapshot.TFR.Start)

	text := telegram.FormatNew(in.Snapshot.TFR, now)

	var out activities.PostMessageOutput
	err := workflow.ExecuteActivity(actx, "PostMessage", activities.PostMessageInput{
		Text: text,
	}).Get(ctx, &out)
	if err != nil {
		return err
	}
	log.Info(
		"annouced TFR",
		"notam_id", in.NotamID,
		"message_id", out.MessageID,
		"pending", announcedWhilePending)

	// Double check if tfr is new or just activated

	if announcedWhilePending {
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
			ReplyTo: out.MessageID, // thread under the annoucement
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
			"replay_to", out.MessageID)
	}

	return nil
}
