package workflows

import (
	"context"
	"testing"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"

	"github.com/chithihuynh/tfrNotification/internal/activities"
	"github.com/chithihuynh/tfrNotification/internal/faa"
)

// pollerStub stands in for all three activities the poller calls. The fields
// above the line say what the stubs should do; the fields below record what
// actually happened.
type pollerStub struct {
	fetch    *activities.FetchAndFilterOutput
	fetchErr error

	// ensureErr maps a NOTAM id to the error EnsureLifecycle should return for
	// it. An id absent from the map succeeds.
	ensureErr map[string]error

	reconcile    *activities.ReconcileRemovalsOutput
	reconcileErr error

	// ---------

	ensureCalls    []string
	reconcileCalls []activities.ReconcileRemovalsInput
}

func (s *pollerStub) register(env *testsuite.TestWorkflowEnvironment) {
	env.RegisterActivityWithOptions(
		func(_ context.Context) (*activities.FetchAndFilterOutput, error) {
			if s.fetchErr != nil {
				return nil, s.fetchErr
			}
			return s.fetch, nil
		},
		activity.RegisterOptions{Name: activities.FetchAndFilterName})

	env.RegisterActivityWithOptions(
		func(_ context.Context, in activities.EnsureLifecycleInput) (*activities.EnsureLifecycleOutput, error) {
			var notamID string
			if in.Snapshot.TFR != nil {
				notamID = in.Snapshot.TFR.NotamID
			}
			s.ensureCalls = append(s.ensureCalls, notamID)

			if err, bad := s.ensureErr[notamID]; bad {
				return nil, err
			}
			return &activities.EnsureLifecycleOutput{
				WorkflowID: activities.LifecycleWorkflowID(notamID),
				RunID:      "test-run",
			}, nil
		},
		activity.RegisterOptions{Name: activities.EnsureLifecycleName})

	env.RegisterActivityWithOptions(
		func(_ context.Context, in activities.ReconcileRemovalsInput) (*activities.ReconcileRemovalsOutput, error) {
			s.reconcileCalls = append(s.reconcileCalls, in)

			if s.reconcileErr != nil {
				return nil, s.reconcileErr
			}
			if s.reconcile != nil {
				return s.reconcile, nil
			}
			return &activities.ReconcileRemovalsOutput{}, nil
		},
		activity.RegisterOptions{Name: activities.ReconcileRemovalsName})
}

// snapshot builds a TFRSnapshot from a fixture, the way FetchAndFilterTFRs
// would.
func snapshot(t *testing.T, fixture string, entry faa.ListEntry) activities.TFRSnapshot {
	tfr := loadTFR(t, fixture, entry)
	return activities.TFRSnapshot{
		TFR:         tfr,
		FingerPrint: tfr.Fingerprint(),
	}
}

// Happy path
// Two matches, nothing removed: both get a lifecycle workflow, and
// reconciliation is handed the full seen list.
func TestPollerEnsuresEveryMatch(t *testing.T) {
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()

	entryA := faa.ListEntry{
		NotamID: "6/5678", Type: "HAZARDS", Facility: "ZDV", State: "CO",
		Description: "15NM W of Fort Collins, CO, Tuesday, September 22, 2026 UTC",
	}
	entryB := faa.ListEntry{
		NotamID: "6/4198", Type: "HAZARDS", Facility: "ZDV", State: "CO",
		Description: "PAGOSA SPRINGS, CO, Sunday, November 1, 2026 UTC",
	}

	stub := &pollerStub{
		fetch: &activities.FetchAndFilterOutput{
			Matches: []activities.TFRSnapshot{
				snapshot(t, "detail_6_5678_wildfire.xml", entryA),
				snapshot(t, "detail_6_5678_wildfire.xml", entryB),
			},
			// Every id in the list, matched or not. The two matches plus three
			// that did not match the region.
			SeenIDs:  []string{"6/5678", "6/4198", "6/1111", "6/2222", "6/3333"},
			ListSize: 5,
		},
	}
	stub.register(env)

	env.ExecuteWorkflow(TFRPollerWorkflow)

	if !env.IsWorkflowCompleted() {
		t.Fatal("the poller should complete; it has no waits")
	}
	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("workflow returned an error: %v", err)
	}

	var out PollerOutput
	if err := env.GetWorkflowResult(&out); err != nil {
		t.Fatalf("could not decode the result: %v", err)
	}

	// --- one EnsureLifecycle per match, in list order --------------------

	if len(stub.ensureCalls) != 2 {
		t.Fatalf("EnsureLifecycle called %d times, want 2: %v",
			len(stub.ensureCalls), stub.ensureCalls)
	}
	if stub.ensureCalls[0] != "6/5678" || stub.ensureCalls[1] != "6/4198" {
		t.Errorf("ensured %v, want [6/5678 6/4198] in that order", stub.ensureCalls)
	}

	if out.Ensured != 2 {
		t.Errorf("Ensured = %d, want 2", out.Ensured)
	}
	if out.Matches != 2 {
		t.Errorf("Matches = %d, want 2", out.Matches)
	}
	if out.ListSize != 5 {
		t.Errorf("ListSize = %d, want 5", out.ListSize)
	}
	if len(out.SoftErrors) != 0 {
		t.Errorf("want no soft errors, got %v", out.SoftErrors)
	}

	// --- reconciliation gets the WHOLE seen list, not just the matches ---

	if len(stub.reconcileCalls) != 1 {
		t.Fatalf("ReconcileRemovals called %d times, want 1", len(stub.reconcileCalls))
	}

	rec := stub.reconcileCalls[0]
	if len(rec.SeenIDs) != 5 {
		t.Errorf("reconcile got %d seen ids, want all 5. Passing only the "+
			"matches would make every unmatched-but-present TFR look removed",
			len(rec.SeenIDs))
	}
	if rec.ListSize != 5 {
		t.Errorf("reconcile got ListSize %d, want 5 — it is the sanity check "+
			"against a truncated feed", rec.ListSize)
	}
}
