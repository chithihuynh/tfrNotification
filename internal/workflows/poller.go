// Package workflows holds the deterministic orchestration code.
//
// Nothing in this package may call time.Now, do I/O, use maps in an
// order-dependent way, or generate randomness. All of that lives in activities;
// workflow code uses workflow.Now, workflow.Sleep and workflow.NewTimer so that
// a replay reproduces the original decisions exactly.
package workflows

import (
	"time"

	"go.temporal.io/sdk/workflow"

	"github.com/chithihuynh/tfrNotification/internal/activities"
)

// PollerWorkflow is one polling pass, driven by a Temporal Schedule.
//
// It is deliberately short-lived and stateless: the Schedule owns the cadence
// and each run starts fresh. State about a given TFR lives in that TFR's own
// lifecycle workflow, not here.
func PollerWorkflow(ctx workflow.Context, in activities.PollerInput) (*activities.PollerOutput, error) {
	log := workflow.GetLogger(ctx)
	log.Info("poll starting")

	actx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		// The FAA list plus a detail fetch per new candidate; generous enough
		// for a cold cache on the first poll after a restart.
		StartToCloseTimeout: 5 * time.Minute,
		HeartbeatTimeout:    0,
		RetryPolicy:         activities.DefaultRetryPolicy(),
	})

	var poll activities.FetchAndFilterOutput
	if err := workflow.ExecuteActivity(actx, activities.FetchAndFilterName).Get(ctx, &poll); err != nil {
		return nil, err
	}

	out := &activities.PollerOutput{
		ListSize:       poll.ListSize,
		CandidateCount: poll.CandidateCount,
		MatchCount:     len(poll.Matches),
		SoftErrors:     poll.SoftErrors,
	}

	// Start or sync a lifecycle workflow per match.
	//
	// These run sequentially rather than concurrently. A poll handles a handful
	// of TFRs at most, and sequential execution keeps the workflow history
	// small and trivially deterministic. If the Front Range ever sees dozens of
	// simultaneous TFRs, this is the place to fan out with futures.
	for _, m := range poll.Matches {
		var res activities.EnsureLifecycleOutput
		err := workflow.ExecuteActivity(actx, activities.EnsureLifecycleName, activities.EnsureLifecycleInput{
			Snapshot:  m,
			TaskQueue: in.TaskQueue,
		}).Get(ctx, &res)
		if err != nil {
			// One TFR failing to start must not abandon the rest of the poll.
			log.Error("could not ensure lifecycle workflow",
				"notam_id", m.TFR.NotamID, "error", err)
			out.SoftErrors = append(out.SoftErrors,
				"ensure "+m.TFR.NotamID+": "+err.Error())
			continue
		}
		out.StartedOrSynced++
	}

	// Tell workflows whose NOTAM has left the list that it is gone.
	var removed activities.SignalRemovedOutput
	if err := workflow.ExecuteActivity(actx, activities.SignalRemovedName, activities.SignalRemovedInput{
		SeenIDs: poll.SeenIDs,
	}).Get(ctx, &removed); err != nil {
		log.Error("could not reconcile removed TFRs", "error", err)
		out.SoftErrors = append(out.SoftErrors, "reconcile removals: "+err.Error())
	} else {
		out.RemovedSignalled = len(removed.RemovedIDs)
	}

	log.Info("poll complete",
		"list_size", out.ListSize,
		"matches", out.MatchCount,
		"started_or_synced", out.StartedOrSynced,
		"removed", out.RemovedSignalled,
		"soft_errors", len(out.SoftErrors))

	return out, nil
}
