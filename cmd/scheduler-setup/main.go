// Command scheduler-setup creates, updates, triggers or deletes the Temporal
// Schedule that drives the TFR poller.
//
// It talks only to Temporal. It deliberately does NOT call
// cfg.RequireTelegram(): a tool whose entire job is registering a cron entry
// has no business refusing to run because a bot token is missing.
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
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"

	"github.com/chithihuynh/tfrNotification/internal/activities"
	"github.com/chithihuynh/tfrNotification/internal/config"
)

// main does nothing but report failure. The real work is in run(), because
// os.Exit skips deferred calls — including the c.Close() below.
func main() {
	if err := run(); err != nil {
		slog.Error("scheduler-setup failed", "err", err)
		os.Exit(1)
	}
}

func run() error {
	// One flag per Makefile target: `make schedule` (neither flag),
	// `make schedule-trigger`, `make schedule-delete`.
	trigger := flag.Bool("trigger", false,
		"run one poll immediately, outside the normal cadence")
	del := flag.Bool("delete", false,
		"delete the schedule (running polls are unaffected)")
	flag.Parse()

	if *trigger && *del {
		return fmt.Errorf("-trigger and -delete are mutually exclusive")
	}

	cfg, warnings, err := config.Load()
	if err != nil {
		return err
	}

	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(log)
	for _, w := range warnings {
		log.Warn(w)
	}

	// No cfg.RequireTelegram() call. That is the point of the split.

	c, err := client.Dial(client.Options{
		HostPort:  cfg.TemporalHostPort,
		Namespace: cfg.TemporalNamespace,
	})
	if err != nil {
		return fmt.Errorf("dial temporal at %s: %w", cfg.TemporalHostPort, err)
	}
	defer c.Close()

	ctx := context.Background()

	// GetHandle does not call the server and does not check that the schedule
	// exists. It is just a typed reference; the operations on it are what fail
	// if there is nothing there.
	handle := c.ScheduleClient().GetHandle(ctx, activities.PollerScheduleID)

	switch {
	case *del:
		return deleteSchedule(ctx, handle, log)
	case *trigger:
		return triggerSchedule(ctx, handle, log)
	default:
		return createOrUpdate(ctx, c, cfg, log)
	}
}

// createOrUpdate registers the poller schedule.
//
// For now it only creates. Piece 4 handles the case where one already exists.
func createOrUpdate(ctx context.Context, c client.Client, cfg *config.Config, log *slog.Logger) error {
	opts := client.ScheduleOptions{
		ID: activities.PollerScheduleID,

		Spec: client.ScheduleSpec{
			// Fire every POLL_INTERVAL. An interval spec is counted from the
			// Unix epoch, not from whenever this command ran, so re-registering
			// the schedule does not shift the cadence.
			Intervals: []client.ScheduleIntervalSpec{
				{Every: cfg.PollInterval},
			},

			// Spread each firing randomly across this window. Without it a
			// five-minute schedule fires exactly at :00, :05, :10 — the same
			// instant as every other five-minute cron on the internet,
			// including whatever else is pulling the FAA list.
			Jitter: 30 * time.Second,
		},

		// A slow poll delays the next one instead of running alongside it.
		Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP,

		// If the whole fleet was down when firings were due, do not try to make
		// up more than a minute's worth on the way back.
		//
		// A catchup firing does not replay old data — it runs the poller, which
		// fetches the FAA list as it is NOW. So 72 missed firings would be 72
		// IDENTICAL polls in rapid succession, hammering an unauthenticated
		// endpoint to learn exactly what the first one learned.
		//
		// Nothing is lost by dropping them. The poller is stateless and
		// reconstructive: one fresh poll ensures a lifecycle for everything on
		// the current list and reconciles everything that has gone, however
		// long the outage was.
		CatchupWindow: time.Minute,

		Action: &client.ScheduleWorkflowAction{
			ID:        activities.PollerWorkflowID,
			Workflow:  activities.PollerWorkflowType,
			TaskQueue: cfg.TemporalTaskQueue,

			// No Args. TFRPollerWorkflow takes only a workflow.Context — each
			// firing is a fresh execution with nothing handed to it.

			// A poll that cannot finish inside its own cadence is not worth
			// finishing. Without this, one wedged poll would block every future
			// firing forever, because SKIP politely waits for it.
			WorkflowExecutionTimeout: cfg.PollInterval,
		},
	}

	_, err := c.ScheduleClient().Create(ctx, opts)
	if err == nil {
		log.Info("schedule created",
			"schedule_id", activities.PollerScheduleID,
			// .String(), because slog's JSON handler encodes a time.Duration
			// as raw nanoseconds: 300000000000 rather than "5m0s".
			"interval", cfg.PollInterval.String(),
			"task_queue", cfg.TemporalTaskQueue)
		return nil
	}

	// Anything other than "one is already registered" is a real failure.
	if !errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
		return fmt.Errorf("create schedule %s: %w", activities.PollerScheduleID, err)
	}

	// It exists. Bring it in line with the current config rather than failing,
	// so `make schedule` is safe to re-run after changing POLL_INTERVAL.
	handle := c.ScheduleClient().GetHandle(ctx, activities.PollerScheduleID)

	err = handle.Update(ctx, client.ScheduleUpdateOptions{
		// DoUpdate is read-modify-write, run by the SDK against the schedule's
		// current state. The server rejects the write if the schedule changed
		// underneath, so two operators running this at once cannot interleave.
		DoUpdate: func(in client.ScheduleUpdateInput) (*client.ScheduleUpdate, error) {
			// Start from what is actually on the server, so anything this tool
			// does not manage is carried across untouched.
			sched := in.Description.Schedule

			sched.Spec = &opts.Spec
			sched.Action = opts.Action

			if sched.Policy == nil {
				sched.Policy = &client.SchedulePolicies{}
			}
			sched.Policy.Overlap = opts.Overlap
			sched.Policy.CatchupWindow = opts.CatchupWindow

			// Deliberately NOT touching sched.State.Paused. If an operator
			// paused this schedule during an FAA outage, re-running
			// `make schedule` must not quietly start it polling again.

			return &client.ScheduleUpdate{Schedule: &sched}, nil
		},
	})
	if err != nil {
		return fmt.Errorf("update schedule %s: %w", activities.PollerScheduleID, err)
	}

	log.Info("schedule updated",
		"schedule_id", activities.PollerScheduleID,
		"interval", cfg.PollInterval.String(),
		"task_queue", cfg.TemporalTaskQueue)

	return nil
}

// triggerSchedule runs one poll immediately, without waiting for the next
// firing and without shifting the cadence — the schedule's own timing is
// untouched.
func triggerSchedule(ctx context.Context, handle client.ScheduleHandle, log *slog.Logger) error {
	err := handle.Trigger(ctx, client.ScheduleTriggerOptions{
		// ALLOW_ALL, deliberately NOT the schedule's own SKIP.
		//
		// A manual trigger is a person at a terminal asking for a poll now.
		// Honouring SKIP would mean the command silently does nothing whenever
		// a scheduled poll happens to be running, which reads as "the tool is
		// broken" rather than "the tool politely declined".
		Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_ALLOW_ALL,
	})
	if err != nil {
		return fmt.Errorf("trigger schedule %s: %w", activities.PollerScheduleID, err)
	}

	log.Info("poll triggered",
		"schedule_id", activities.PollerScheduleID,
		"note", "watch the worker log, or `temporal workflow list`")

	return nil
}

// deleteSchedule removes the schedule.
//
// This stops future polls. It does NOT touch anything already running: not the
// poll in flight, and not the lifecycle workflows previous polls started. Those
// keep waiting on their own timers, and simply stop receiving sync and removal
// signals.
func deleteSchedule(ctx context.Context, handle client.ScheduleHandle, log *slog.Logger) error {
	if err := handle.Delete(ctx); err != nil {
		return fmt.Errorf("delete schedule %s: %w", activities.PollerScheduleID, err)
	}

	log.Warn("schedule deleted; nothing will poll until it is recreated",
		"schedule_id", activities.PollerScheduleID,
		"note", "existing lifecycle workflows keep running, unsignalled")

	return nil
}
