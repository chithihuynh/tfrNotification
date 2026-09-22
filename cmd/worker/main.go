// Command worker runs the Temporal worker that executes the TFR notifier's
// workflows and activities.
package main

import (
	"context"
	"log/slog"
	"os"

	// Embed the timezone database so America/Denver resolves even in a scratch
	// container with no system tzdata. Message formatting depends on it.
	_ "time/tzdata"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"github.com/chithihuynh/tfrNotification/internal/activities"
	"github.com/chithihuynh/tfrNotification/internal/config"
	"github.com/chithihuynh/tfrNotification/internal/faa"
	"github.com/chithihuynh/tfrNotification/internal/filter"
	"github.com/chithihuynh/tfrNotification/internal/geo"
	"github.com/chithihuynh/tfrNotification/internal/telegram"
	"github.com/chithihuynh/tfrNotification/internal/workflows"
)

func main() {
	if err := run(); err != nil {
		slog.Error("worker exited with error", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, warnings, err := config.Load()
	if err != nil {
		return err
	}

	log := newLogger(cfg.LogLevel)
	slog.SetDefault(log)
	for _, w := range warnings {
		log.Warn(w)
	}

	// The worker posts, so it needs credentials; fail before doing any work.
	if err := cfg.RequireTelegram(); err != nil {
		return err
	}

	// Fail fast if the timezone database is unavailable: the service would
	// otherwise render UTC while labelling it Mountain Time.
	if _, err := telegram.MountainLocation(); err != nil {
		return err
	}

	// Headline label must match what the active filter selects.
	telegram.SetRegionLabel(cfg.RegionLabel)

	// Region is required for front_range mode and merely unused in state mode.
	var region *geo.Region
	if cfg.FilterMode == config.FilterFrontRange {
		region, err = geo.LoadRegion(cfg.RegionGeoJSONPath, cfg.RegionBufferNM)
		if err != nil {
			return err
		}
		log.Info("loaded region",
			"name", region.Name(),
			"path", cfg.RegionGeoJSONPath,
			"polygons", len(region.Polygons),
			"buffer_nm", cfg.RegionBufferNM)
	}

	faaClient := faa.NewClient()
	cache := faa.NewDetailCache(faaClient, faa.DefaultCacheTTL)

	f, err := filter.New(cfg.FilterMode, region, cache)
	if err != nil {
		return err
	}

	var poster telegram.Poster
	if cfg.DryRun {
		log.Warn("DRY_RUN is enabled: messages will be logged, not posted")
		poster = telegram.NewDryRunClient(log)
	} else {
		poster = telegram.NewClient(cfg.TelegramBotToken, cfg.TelegramChannelID, log)
	}

	c, err := client.Dial(client.Options{
		HostPort:  cfg.TemporalHostPort,
		Namespace: cfg.TemporalNamespace,
		Logger:    newTemporalLogger(log),
	})
	if err != nil {
		return err
	}
	defer c.Close()

	acts := &activities.Activities{
		FAA:      faaClient,
		Cache:    cache,
		Filter:   f,
		Telegram: poster,
		Temporal: c,
		Cfg:      cfg,
		Log:      log,
	}

	// Post and pin the standing disclaimer if the channel has none. A failure
	// here is logged but not fatal: a missing pin should not stop TFR alerts.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if _, err := acts.PinDisclaimer(ctx); err != nil {
		log.Error("could not post or pin the disclaimer", "error", err)
	}

	w := worker.New(c, cfg.TemporalTaskQueue, worker.Options{})

	w.RegisterWorkflowWithOptions(workflows.PollerWorkflow,
		workflow.RegisterOptions{Name: activities.PollerWorkflowType})
	w.RegisterWorkflowWithOptions(workflows.TFRLifecycleWorkflow,
		workflow.RegisterOptions{Name: activities.LifecycleWorkflowType})

	w.RegisterActivityWithOptions(acts.FetchAndFilterTFRs,
		activity.RegisterOptions{Name: activities.FetchAndFilterName})
	w.RegisterActivityWithOptions(acts.EnsureLifecycleWorkflow,
		activity.RegisterOptions{Name: activities.EnsureLifecycleName})
	w.RegisterActivityWithOptions(acts.SignalRemovedTFRs,
		activity.RegisterOptions{Name: activities.SignalRemovedName})
	w.RegisterActivityWithOptions(acts.PostMessage,
		activity.RegisterOptions{Name: activities.PostMessageName})
	w.RegisterActivityWithOptions(acts.RefreshDetail,
		activity.RegisterOptions{Name: activities.RefreshDetailName})
	w.RegisterActivityWithOptions(acts.PinDisclaimer,
		activity.RegisterOptions{Name: activities.PinDisclaimerName})
	w.RegisterActivityWithOptions(acts.CheckRegionOverlap,
		activity.RegisterOptions{Name: activities.CheckRegionName})

	log.Info("worker starting",
		"task_queue", cfg.TemporalTaskQueue,
		"namespace", cfg.TemporalNamespace,
		"filter_mode", cfg.FilterMode,
		"dry_run", cfg.DryRun)

	// InterruptCh handles SIGINT and SIGTERM and gives Run the
	// <-chan interface{} it expects.
	return w.Run(worker.InterruptCh())
}

func newLogger(level string) *slog.Logger {
	var l slog.Level
	if err := l.UnmarshalText([]byte(level)); err != nil {
		l = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: l}))
}
