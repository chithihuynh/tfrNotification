package workflows

import (
	"context"
	"errors"
	"strings"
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

// A per-TFR failure is soft: the other matches are still ensured, the poll
// still reconciles, and the workflow still completes. One malformed NOTAM
// must not stop eleven healthy ones from being tracked.
func TestPollerSoftFailsOneTFR(t *testing.T) {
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
			SeenIDs:  []string{"6/5678", "6/4198"},
			ListSize: 2,
		},
		// The second one fails every attempt.
		ensureErr: map[string]error{
			"6/4198": errors.New("could not start workflow"),
		},
	}
	stub.register(env)

	env.ExecuteWorkflow(TFRPollerWorkflow)

	// --- the headline: a failed TFR does not fail the poll ----------------

	if !env.IsWorkflowCompleted() {
		t.Fatal("the poll should complete despite one TFR failing")
	}
	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("a per-TFR failure must be soft, but the workflow errored: %v", err)
	}

	var out PollerOutput
	if err := env.GetWorkflowResult(&out); err != nil {
		t.Fatalf("could not decode the result: %v", err)
	}

	// --- the good one still got through -----------------------------------

	if out.Ensured != 1 {
		t.Errorf("Ensured = %d, want 1 (6/5678 succeeded, 6/4198 did not)",
			out.Ensured)
	}
	if countCalls(stub.ensureCalls, "6/5678") != 1 {
		t.Errorf("6/5678 should have been ensured exactly once, calls: %v",
			stub.ensureCalls)
	}

	// --- the bad one was retried, then recorded ---------------------------

	// MaximumAttempts is 3, so the failing activity is tried three times
	// before Get returns an error. Seeing 3 here is the retry policy working;
	// seeing 1 would mean retries are off, and seeing many more would mean
	// MaximumAttempts is unset and only ScheduleToCloseTimeout stopped it.
	if n := countCalls(stub.ensureCalls, "6/4198"); n != 3 {
		t.Errorf("6/4198 was attempted %d times, want 3 (MaximumAttempts)", n)
	}

	if len(out.SoftErrors) != 1 {
		t.Fatalf("want 1 soft error, got %d: %v", len(out.SoftErrors), out.SoftErrors)
	}
	if !strings.Contains(out.SoftErrors[0], "6/4198") {
		t.Errorf("the soft error should name the TFR that failed: %q",
			out.SoftErrors[0])
	}

	// --- and reconciliation still happened --------------------------------

	if len(stub.reconcileCalls) != 1 {
		t.Errorf("reconciliation should still run after a per-TFR failure, "+
			"got %d calls", len(stub.reconcileCalls))
	}
}

// A failed reconciliation is soft. The ensures above it already succeeded —
// their side effects are real and cannot be undone by failing the workflow —
// and the next poll retries reconciliation five minutes later.
func TestPollerSoftFailsOnReconcile(t *testing.T) {
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()

	entry := faa.ListEntry{
		NotamID: "6/5678", Type: "HAZARDS", Facility: "ZDV", State: "CO",
		Description: "15NM W of Fort Collins, CO, Tuesday, September 22, 2026 UTC",
	}

	stub := &pollerStub{
		fetch: &activities.FetchAndFilterOutput{
			Matches:  []activities.TFRSnapshot{snapshot(t, "detail_6_5678_wildfire.xml", entry)},
			SeenIDs:  []string{"6/5678"},
			ListSize: 1,
		},
		reconcileErr: errors.New("visibility store unavailable"),
	}
	stub.register(env)

	env.ExecuteWorkflow(TFRPollerWorkflow)

	// --- soft: the poll still succeeds ------------------------------------

	if !env.IsWorkflowCompleted() {
		t.Fatal("the workflow should have finished")
	}
	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("a failed reconciliation must be soft, but the workflow "+
			"errored: %v", err)
	}

	var out PollerOutput
	if err := env.GetWorkflowResult(&out); err != nil {
		t.Fatalf("could not decode the result: %v", err)
	}

	// --- the work that DID happen is still reported -----------------------

	// This is the reason it is soft. EnsureLifecycle already started a
	// lifecycle workflow; that side effect is real whatever happens next.
	if out.Ensured != 1 {
		t.Errorf("Ensured = %d, want 1 — the ensure succeeded before "+
			"reconciliation failed", out.Ensured)
	}

	// --- but the failure is recorded, not swallowed -----------------------

	if len(out.SoftErrors) != 1 {
		t.Fatalf("want 1 soft error, got %d: %v", len(out.SoftErrors), out.SoftErrors)
	}
	if !strings.Contains(out.SoftErrors[0], "reconcile") {
		t.Errorf("the soft error should say which step failed: %q",
			out.SoftErrors[0])
	}

	// --- and nothing was cancelled ----------------------------------------

	// The safe direction. A reconciliation that fails outright signals
	// nothing, rather than signalling some TFRs on bad information.
	if len(out.Signalled) != 0 {
		t.Errorf("a failed reconciliation must not report signals: %v",
			out.Signalled)
	}

	if n := len(stub.reconcileCalls); n != 3 {
		t.Errorf("reconciliation was attempted %d times, want 3 "+
			"(MaximumAttempts)", n)
	}
}

// A failed fetch is hard. With no list there is nothing to ensure, and
// reconciling against an empty seen list would cancel every tracked TFR.
func TestPollerHardFailsOnFetch(t *testing.T) {
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()

	stub := &pollerStub{
		fetchErr: errors.New("FAA returned 503"),
	}
	stub.register(env)

	env.ExecuteWorkflow(TFRPollerWorkflow)

	// "Completed" means finished, not succeeded — a workflow that returns an
	// error is still completed.
	if !env.IsWorkflowCompleted() {
		t.Fatal("the workflow should have finished")
	}

	if err := env.GetWorkflowError(); err == nil {
		t.Fatal("a failed fetch must fail the poll, not be swallowed")
	}

	// --- nothing downstream ran -------------------------------------------

	if len(stub.ensureCalls) != 0 {
		t.Errorf("there is nothing to ensure with no list, got %v",
			stub.ensureCalls)
	}

	// The important one. This is the mass-false-cancellation guard.
	if len(stub.reconcileCalls) != 0 {
		t.Errorf("reconciliation must NOT run after a failed fetch — it would "+
			"compare every running lifecycle workflow against zero seen ids "+
			"and signal all of them removed. Got %d calls",
			len(stub.reconcileCalls))
	}
}

// countCalls reports how many times notamID appears in calls.
func countCalls(calls []string, notamID string) int {
	n := 0
	for _, c := range calls {
		if c == notamID {
			n++
		}
	}
	return n
}
