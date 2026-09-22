package workflows

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"

	"github.com/chithihuynh/tfrNotification/internal/activities"
	"github.com/chithihuynh/tfrNotification/internal/faa"
)

// ensureRecorder records which TFRs the poller asked to start or sync, which is
// where the dedupe behaviour is visible from outside.
type ensureRecorder struct {
	mu sync.Mutex
	// calls counts EnsureLifecycle calls per NOTAM id.
	calls map[string]int
	// started tracks which workflow ids exist, mimicking SignalWithStart:
	// the first call starts, later ones only signal.
	started map[string]bool
	failFor map[string]error
}

func newEnsureRecorder() *ensureRecorder {
	return &ensureRecorder{
		calls:   map[string]int{},
		started: map[string]bool{},
		failFor: map[string]error{},
	}
}

func (e *ensureRecorder) ensure(in activities.EnsureLifecycleInput) (*activities.EnsureLifecycleOutput, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	id := in.Snapshot.TFR.NotamID
	if err := e.failFor[id]; err != nil {
		return nil, err
	}

	e.calls[id]++
	wfID := activities.LifecycleWorkflowID(id)
	fresh := !e.started[wfID]
	e.started[wfID] = true

	return &activities.EnsureLifecycleOutput{
		WorkflowID: wfID,
		RunID:      "run-" + id,
		Started:    fresh,
	}, nil
}

func (e *ensureRecorder) callCount(notamID string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.calls[notamID]
}

func (e *ensureRecorder) distinctWorkflows() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.started)
}

type PollerSuite struct {
	suite.Suite
	testsuite.WorkflowTestSuite

	env *testsuite.TestWorkflowEnvironment
	ens *ensureRecorder

	// pollResult is what the stubbed fetch-and-filter activity returns.
	pollResult *activities.FetchAndFilterOutput
	pollErr    error

	// removedSeen captures the SeenIDs the reconciliation activity was given.
	removedSeen   []string
	removedResult *activities.SignalRemovedOutput
	removedErr    error
}

func TestPollerSuite(t *testing.T) {
	suite.Run(t, new(PollerSuite))
}

func (s *PollerSuite) SetupTest() {
	s.env = s.NewTestWorkflowEnvironment()
	s.ens = newEnsureRecorder()
	s.pollResult = &activities.FetchAndFilterOutput{}
	s.pollErr = nil
	s.removedSeen = nil
	s.removedResult = &activities.SignalRemovedOutput{}
	s.removedErr = nil

	s.env.RegisterWorkflowWithOptions(PollerWorkflow,
		workflow.RegisterOptions{Name: activities.PollerWorkflowType})

	s.env.RegisterActivityWithOptions(
		func(_ context.Context) (*activities.FetchAndFilterOutput, error) {
			return s.pollResult, s.pollErr
		},
		activity.RegisterOptions{Name: activities.FetchAndFilterName})

	s.env.RegisterActivityWithOptions(
		func(_ context.Context, in activities.EnsureLifecycleInput) (*activities.EnsureLifecycleOutput, error) {
			return s.ens.ensure(in)
		},
		activity.RegisterOptions{Name: activities.EnsureLifecycleName})

	s.env.RegisterActivityWithOptions(
		func(_ context.Context, in activities.SignalRemovedInput) (*activities.SignalRemovedOutput, error) {
			s.removedSeen = in.SeenIDs
			return s.removedResult, s.removedErr
		},
		activity.RegisterOptions{Name: activities.SignalRemovedName})
}

func makeSnapshot(notamID string) activities.TFRSnapshot {
	tfr := &faa.TFR{NotamID: notamID}
	return activities.TFRSnapshot{TFR: tfr, Fingerprint: "fp-" + notamID}
}

func (s *PollerSuite) runPoll() *activities.PollerOutput {
	s.env.ExecuteWorkflow(activities.PollerWorkflowType, activities.PollerInput{
		TaskQueue: "test-queue",
	})
	s.Require().True(s.env.IsWorkflowCompleted())
	s.Require().NoError(s.env.GetWorkflowError())

	var out activities.PollerOutput
	s.Require().NoError(s.env.GetWorkflowResult(&out))
	return &out
}

func (s *PollerSuite) TestPollStartsOneWorkflowPerMatch() {
	s.pollResult = &activities.FetchAndFilterOutput{
		Matches:        []activities.TFRSnapshot{makeSnapshot("6/5678"), makeSnapshot("6/1234")},
		SeenIDs:        []string{"6/5678", "6/1234", "6/9100"},
		ListSize:       101,
		CandidateCount: 4,
	}

	out := s.runPoll()

	s.Equal(2, out.MatchCount)
	s.Equal(2, out.StartedOrSynced)
	s.Equal(101, out.ListSize)
	s.Equal(4, out.CandidateCount)
	s.Empty(out.SoftErrors)

	s.Equal(1, s.ens.callCount("6/5678"))
	s.Equal(1, s.ens.callCount("6/1234"))
	s.Equal(2, s.ens.distinctWorkflows())

	// The reconciliation step must see every id in the list, not just matches,
	// or a TFR that stopped matching would never be closed out.
	s.Equal([]string{"6/5678", "6/1234", "6/9100"}, s.removedSeen)
}

// The dedupe guarantee, seen from the poller: three polls of the same list
// touch the same single workflow id rather than creating three.
func (s *PollerSuite) TestDuplicatePollsCreateOneWorkflow() {
	snap := makeSnapshot("6/5678")

	for i := 0; i < 3; i++ {
		// A fresh environment per poll, because each scheduled poll is its own
		// workflow execution. The recorder persists across them, standing in
		// for the Temporal server's view of what is already running.
		s.env = s.NewTestWorkflowEnvironment()
		s.env.RegisterWorkflowWithOptions(PollerWorkflow,
			workflow.RegisterOptions{Name: activities.PollerWorkflowType})
		s.env.RegisterActivityWithOptions(
			func(_ context.Context) (*activities.FetchAndFilterOutput, error) {
				return &activities.FetchAndFilterOutput{
					Matches: []activities.TFRSnapshot{snap},
					SeenIDs: []string{"6/5678"},
				}, nil
			},
			activity.RegisterOptions{Name: activities.FetchAndFilterName})
		s.env.RegisterActivityWithOptions(
			func(_ context.Context, in activities.EnsureLifecycleInput) (*activities.EnsureLifecycleOutput, error) {
				return s.ens.ensure(in)
			},
			activity.RegisterOptions{Name: activities.EnsureLifecycleName})
		s.env.RegisterActivityWithOptions(
			func(_ context.Context, _ activities.SignalRemovedInput) (*activities.SignalRemovedOutput, error) {
				return &activities.SignalRemovedOutput{}, nil
			},
			activity.RegisterOptions{Name: activities.SignalRemovedName})

		s.runPoll()
	}

	s.Equal(3, s.ens.callCount("6/5678"), "every poll should reach the ensure activity")
	s.Equal(1, s.ens.distinctWorkflows(),
		"three polls of the same TFR must touch exactly one workflow id")
}

// One TFR failing to start must not abandon the rest of the poll.
func (s *PollerSuite) TestOneFailureDoesNotAbortPoll() {
	s.ens.failFor["6/1234"] = fmt.Errorf("simulated start failure")
	s.pollResult = &activities.FetchAndFilterOutput{
		Matches: []activities.TFRSnapshot{
			makeSnapshot("6/5678"), makeSnapshot("6/1234"), makeSnapshot("6/4106"),
		},
		SeenIDs: []string{"6/5678", "6/1234", "6/4106"},
	}

	out := s.runPoll()

	s.Equal(3, out.MatchCount)
	s.Equal(2, out.StartedOrSynced, "the two healthy TFRs should still be started")
	s.Require().Len(out.SoftErrors, 1)
	s.Contains(out.SoftErrors[0], "6/1234")

	s.Equal(1, s.ens.callCount("6/5678"))
	s.Equal(1, s.ens.callCount("6/4106"))
}

// Soft errors from the filter stage are carried through to the poll result so
// they show up in the Schedule's run history.
func (s *PollerSuite) TestSoftErrorsAreReported() {
	s.pollResult = &activities.FetchAndFilterOutput{
		SeenIDs:    []string{"6/1"},
		SoftErrors: []string{"detail for 6/1: 500"},
	}

	out := s.runPoll()

	s.Require().Len(out.SoftErrors, 1)
	s.Contains(out.SoftErrors[0], "detail for 6/1")
}

// A failure to reconcile removals is logged but must not fail the poll: the
// next poll will try again.
func (s *PollerSuite) TestReconcileFailureIsSoft() {
	s.removedErr = fmt.Errorf("visibility unavailable")
	s.pollResult = &activities.FetchAndFilterOutput{
		Matches: []activities.TFRSnapshot{makeSnapshot("6/5678")},
		SeenIDs: []string{"6/5678"},
	}

	out := s.runPoll()

	s.Equal(1, out.StartedOrSynced, "matches are still started")
	s.NotEmpty(out.SoftErrors, "the reconciliation failure should be reported")
	s.Equal(0, out.RemovedSignalled)
}

func (s *PollerSuite) TestEmptyListIsHandled() {
	s.pollResult = &activities.FetchAndFilterOutput{SeenIDs: []string{}, ListSize: 0}

	out := s.runPoll()

	s.Equal(0, out.MatchCount)
	s.Equal(0, out.StartedOrSynced)
	s.Empty(out.SoftErrors)
}

func (s *PollerSuite) TestRemovalsAreReported() {
	s.removedResult = &activities.SignalRemovedOutput{
		RemovedIDs: []string{"tfr-6_1111", "tfr-6_2222"},
	}
	s.pollResult = &activities.FetchAndFilterOutput{SeenIDs: []string{"6/5678"}}

	out := s.runPoll()
	s.Equal(2, out.RemovedSignalled)
}

func TestLifecycleWorkflowID(t *testing.T) {
	cases := map[string]string{
		"6/4614": "tfr-6_4614",
		"6/1234": "tfr-6_1234",
		"1/9":    "tfr-1_9",
	}
	for in, want := range cases {
		if got := activities.LifecycleWorkflowID(in); got != want {
			t.Errorf("LifecycleWorkflowID(%q) = %q, want %q", in, got, want)
		}
	}
	// The id must be stable: it is the dedupe key.
	require.Equal(t,
		activities.LifecycleWorkflowID("6/4614"),
		activities.LifecycleWorkflowID("6/4614"))
}
