// Command scheduler-setup creates (or updates) the Temporal Schedule that
// drives PollerWorkflow. Run it once after starting Temporal, and again
// whenever POLL_INTERVAL changes.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	"go.temporal.io/sdk/client"

	"github.com/chithihuynh/tfrNotification/internal/activities"
	"github.com/chithihuynh/tfrNotification/internal/config"
)

// ScheduleID is the stable id of the polling schedule.
const ScheduleID = "tfr-poller-schedule"

func main() {
	var (
		remove = flag.Bool("delete", false, "delete the schedule instead of creating it")
		pause  = flag.Bool("pause", false, "pause the schedule")
		resume = flag.Bool("resume", false, "resume a paused schedule")
		once   = flag.Bool("trigger", false, "trigger one poll immediately")
	)
	flag.Parse()

	if err := run(*remove, *pause, *resume, *once); err != nil {
		slog.Error("scheduler-setup failed", "error", err)
		os.Exit(1)
	}
}

func run(remove, pause, resume, trigger bool) error {
	cfg, warnings, err := config.Load()
	if err != nil {
		return err
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, nil))
	for _, w := range warnings {
		log.Warn(w)
	}

	c, err := client.Dial(client.Options{
		HostPort:  cfg.TemporalHostPort,
		Namespace: cfg.TemporalNamespace,
	})
	if err != nil {
		return fmt.Errorf("dial temporal at %s: %w", cfg.TemporalHostPort, err)
	}
	defer c.Close()

	ctx := context.Background()
	handle := c.ScheduleClient().GetHandle(ctx, ScheduleID)

	switch {
	case remove:
		if err := handle.Delete(ctx); err != nil {
			return err
		}
		log.Info("schedule deleted", "schedule_id", ScheduleID)
		return nil

	case pause:
		if err := handle.Pause(ctx, client.SchedulePauseOptions{Note: "paused by scheduler-setup"}); err != nil {
			return err
		}
		log.Info("schedule paused", "schedule_id", ScheduleID)
		return nil

	case resume:
		if err := handle.Unpause(ctx, client.ScheduleUnpauseOptions{Note: "resumed by scheduler-setup"}); err != nil {
			return err
		}
		log.Info("schedule resumed", "schedule_id", ScheduleID)
		return nil

	case trigger:
		if err := handle.Trigger(ctx, client.ScheduleTriggerOptions{
			Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		}); err != nil {
			return err
		}
		log.Info("poll triggered", "schedule_id", ScheduleID)
		return nil
	}

	spec := client.ScheduleSpec{
		Intervals: []client.ScheduleIntervalSpec{{Every: cfg.PollInterval}},
		// Spread load off the exact minute boundary. Cosmetic, but it keeps the
		// FAA request off the same instant as every other five-minute cron.
		Jitter: 30 * time.Second,
	}

	action := &client.ScheduleWorkflowAction{
		ID:        "tfr-poll",
		Workflow:  activities.PollerWorkflowType,
		TaskQueue: cfg.TemporalTaskQueue,
		Args: []any{activities.PollerInput{
			TaskQueue: cfg.TemporalTaskQueue,
		}},
		// One poll should never run longer than the gap to the next one.
		WorkflowExecutionTimeout: cfg.PollInterval,
	}

	_, err = c.ScheduleClient().Create(ctx, client.ScheduleOptions{
		ID:   ScheduleID,
		Spec: spec,
		// SKIP means a slow poll delays the next one rather than running two
		// polls concurrently, which would double-fetch the FAA list.
		Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,
		Action:  action,
	})

	if err != nil {
		var already *serviceerror.WorkflowExecutionAlreadyStarted
		if errors.As(err, &already) || isAlreadyExists(err) {
			log.Info("schedule already exists; updating it", "schedule_id", ScheduleID)
			return handle.Update(ctx, client.ScheduleUpdateOptions{
				DoUpdate: func(in client.ScheduleUpdateInput) (*client.ScheduleUpdate, error) {
					in.Description.Schedule.Spec = &spec
					in.Description.Schedule.Action = action
					return &client.ScheduleUpdate{Schedule: &in.Description.Schedule}, nil
				},
			})
		}
		return err
	}

	log.Info("schedule created",
		"schedule_id", ScheduleID,
		"every", cfg.PollInterval,
		"task_queue", cfg.TemporalTaskQueue)
	return nil
}

// isAlreadyExists recognises the "schedule already exists" error across the
// slightly different types the server and SDK have used for it.
func isAlreadyExists(err error) bool {
	var ae *serviceerror.AlreadyExists
	return errors.As(err, &ae)
}
