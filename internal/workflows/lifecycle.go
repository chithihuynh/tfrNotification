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
	actx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 2 * time.Minute,
	})

	text := telegram.FormatNew(in.Snapshot.TFR, workflow.Now(ctx).UTC())

	var out activities.PostMessageOutput
	err := workflow.ExecuteActivity(actx, "PostMessage", activities.PostMessageInput{
		Text: text,
	}).Get(ctx, &out)
	if err != nil {
		return err
	}

	workflow.GetLogger(ctx).Info("annouced", "message_id", out.MessageID)
	return nil
}
