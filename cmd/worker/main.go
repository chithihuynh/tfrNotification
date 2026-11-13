package main

import (
	"log/slog"
	"os"

	// Embeds the timezone database so America/Denver resolves even on a
	// container with no system tzdata. Message formatting needs it.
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

// main does nothing but report failure. The real work is in run(), because
// os.Exit skips deferred calls — including the c.Close() below.
func main() {
	if err := run(); err != nil {
		slog.Error("worker exited with error", "err", err)
	}
}

func run() error {
	cfg, warnings, err := config.Load()
	if err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(log)
	for _, w := range warnings {
		log.Warn(w)
	}

	// Fail at startup rather than on the first message. The worker is the one
	// binary that actually posts, so it is the one that checks: scheduler-setup
	// only talks to Temporal and must not be held up by a missing bot token.
	if err := cfg.RequireTelegram(); err != nil {
		return err
	}

	telegram.SetRegionLabel(cfg.RegionLabel)

	// --- your dependencies -------------------------------------------------
	// Same construction as cmd/tfrcheck: the region (front_range mode only),
	// an faa.Client, a faa.DetailCache, and a filter.Filter. Then pick a
	// telegram.Poster: NewDryRunClient when cfg.DryRun, else NewClient.
	var region *geo.Region
	if cfg.FilterMode == config.FilterFrontRange {
		region, err = geo.LoadRegion(cfg.RegionGeoJSONPath, cfg.RegionBufferNM)
		if err != nil {
			return err
		}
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

	// --- connect to Temporal ----------------------------------------------
	c, err := client.Dial(client.Options{
		HostPort:  cfg.TemporalHostPort,
		Namespace: cfg.TemporalNamespace,
	})
	if err != nil {
		return err
	}
	defer c.Close()

	acts := &activities.Activities{
		Telegram:  poster,
		FAA:       faaClient,
		Filter:    f,
		Temporal:  c,
		TaskQueue: cfg.TemporalTaskQueue,
		Namespace: cfg.TemporalNamespace,
	}

	// --- register and run -------------------------------------------------
	w := worker.New(c, cfg.TemporalTaskQueue, worker.Options{})

	w.RegisterWorkflowWithOptions(workflows.TFRLifecycleWorkflow,
		workflow.RegisterOptions{Name: activities.LifecycleWorkflowType})
	w.RegisterWorkflowWithOptions(workflows.TFRPollerWorkflow,
		workflow.RegisterOptions{Name: activities.PollerWorkflowType})

	w.RegisterActivityWithOptions(acts.PostMessage,
		activity.RegisterOptions{Name: activities.PostMessageName})
	w.RegisterActivityWithOptions(acts.FetchAndFilterTFRs,
		activity.RegisterOptions{Name: activities.FetchAndFilterName})
	w.RegisterActivityWithOptions(acts.EnsureLifecycle,
		activity.RegisterOptions{Name: activities.EnsureLifecycleName})
	w.RegisterActivityWithOptions(acts.ReconcileRemovals,
		activity.RegisterOptions{Name: activities.ReconcileRemovalsName})
	w.RegisterActivityWithOptions(acts.CheckRegion,
		activity.RegisterOptions{Name: activities.CheckRegionName})

	log.Info("worker starting",
		"task_queue", cfg.TemporalTaskQueue,
		"filter_mode", cfg.FilterMode,
		"dry_run", cfg.DryRun)

	// Blocks until SIGINT or SIGTERM. InterruptCh handles the signals and
	// returns the <-chan interface{} that Run expects.
	return w.Run(worker.InterruptCh())
}
