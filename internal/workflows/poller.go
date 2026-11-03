package workflows

import (
	"time"

	"github.com/chithihuynh/tfrNotification/internal/activities"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

// PollerOutput is what one poll did. It is returned rather than only logged so
// that `temporal workflow show` on a past run tells you what happened.
type PollerOutput struct {
	ListSize   int      `json:"list_size"`
	Matches    int      `json:"matches"`
	Ensured    int      `json:"ensured"`
	Signalled  []string `json:"signalled,omitempty"`
	Skipped    string   `json:"skipped,omitempty"`
	SoftErrors []string `json:"soft_errors,omitempty"`
}

// TFRPollerWorkflow is one poll: fetch the FAA list, make sure every match has
// a lifecycle workflow holding the current snapshot, then signal any tracked
// TFR that has vanished.
//
// It takes no input. Each Schedule firing is a fresh execution with no memory
// of the last one — the set of running lifecycle workflows is the only state
// that carries across polls.
func TFRPollerWorkflow(ctx workflow.Context) (*PollerOutput, error) {
	log := workflow.GetLogger(ctx)

	actx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout:    30 * time.Second,
		ScheduleToCloseTimeout: 2 * time.Minute,
		RetryPolicy: &temporal.RetryPolicy{
			MaximumAttempts: 3,
		},
	})

	out := &PollerOutput{}

	// --- 1. fetch and filter ------------------------------------------------

	// Where the activity's result will be decoded.
	var ff activities.FetchAndFilterOutput

	// FetchAndFilterTFRs takes only a context, so no input argument follows
	// the name. actx carries the timeouts and retry policy.
	future := workflow.ExecuteActivity(actx, activities.FetchAndFilterName)

	// Blocks until the activity finishes (including its retries), then
	// decodes the result into ff.
	err := future.Get(ctx, &ff)
	if err != nil {
		// Hard failure. With no list there is nothing to ensure, and nothing
		// trustworthy to reconcile against — an empty SeenIDs would make every
		// tracked TFR look removed.
		return nil, err //  what should the poll do with no list: give up, fail the whole poll
	}

	out.ListSize = ff.ListSize
	out.Matches = len(ff.Matches)

	log.Info("poll fetched",
		"list_size", ff.ListSize,
		"matches", len(ff.Matches),
		"seen", len(ff.SeenIDs))

	// --- 2. one lifecycle workflow per match --------------------------------

	for _, m := range ff.Matches {
		var notamID string
		if m.TFR != nil {
			notamID = m.TFR.NotamID
		}

		var ens activities.EnsureLifecycleOutput
		err := workflow.ExecuteActivity(actx, activities.EnsureLifecycleName,
			activities.EnsureLifecycleInput{Snapshot: m}).Get(ctx, &ens)
		if err != nil {
			// Soft. One malformed NOTAM must not stop the other eleven from
			// being tracked.
			log.Error("could not ensure lifecycle",
				"notam_id", notamID, "error", err)
			out.SoftErrors = append(out.SoftErrors, notamID+": "+err.Error())
			continue
		}

		out.Ensured++
	}

	// --- 3. reconcile removals ----------------------------------------------

	var rec activities.ReconcileRemovalsOutput
	err = workflow.ExecuteActivity(actx, activities.ReconcileRemovalsName,
		activities.ReconcileRemovalsInput{
			SeenIDs:  ff.SeenIDs,
			ListSize: ff.ListSize,
		}).Get(ctx, &rec)
	if err != nil {
		// Soft. The poll already did its useful work above; a failed
		// reconciliation delays noticing a removal by five minutes.
		log.Error("could not reconcile removals", "error", err)
		out.SoftErrors = append(out.SoftErrors, "reconcile: "+err.Error())
		return out, nil
	}

	out.Signalled = rec.Signalled
	out.Skipped = rec.Skipped
	out.SoftErrors = append(out.SoftErrors, rec.SoftErrors...)

	if rec.Skipped != "" {
		log.Warn("skipped reconciliation", "reason", rec.Skipped)
	}

	return out, nil

}
