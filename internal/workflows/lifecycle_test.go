package workflows

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"

	"github.com/chithihuynh/tfrNotification/internal/activities"
	"github.com/chithihuynh/tfrNotification/internal/faa"
)

// Workflows are tested with testsuite, which runs them in-process with a
// simulated clock. No Temporal server, no worker, no network.
//
//	go test -v ./internal/workflows/
func TestTFRLifecycleWorkflowAnnounces(t *testing.T) {
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()

	// Stand in for the real activity. It is registered under the SAME name the
	// workflow asks for — "PostMessage" — because that string is how Temporal
	// resolves activities, not the Go function identity.
	//
	// Registering a real function rather than a mock means the compiler checks
	// the signature, and the workflow exercises the same serialisation path it
	// would in production.
	var posted activities.PostMessageInput
	env.RegisterActivityWithOptions(
		func(_ context.Context, in activities.PostMessageInput) (*activities.PostMessageOutput, error) {
			posted = in
			return &activities.PostMessageOutput{MessageID: 4242}, nil
		},
		activity.RegisterOptions{Name: "PostMessage"})

	tfr := loadTFR(t, "detail_6_5678_wildfire.xml", faa.ListEntry{
		NotamID: "6/5678", Type: "HAZARDS", Facility: "ZDV", State: "CO",
		Description: "15NM W of Fort Collins, CO, Tuesday, September 22, 2026 UTC",
	})

	// SetStartTime controls the simulated clock. An hour after the TFR became
	// effective, so it is already in force.
	env.SetStartTime(tfr.Start.Add(time.Hour))

	env.ExecuteWorkflow(TFRLifecycleWorkflow, LifecycleInput{
		NotamID: tfr.NotamID,
		Snapshot: activities.TFRSnapshot{
			TFR:         tfr,
			FingerPrint: tfr.Fingerprint(),
		},
	})

	// Two separate checks: did it finish, and did it finish successfully.
	if !env.IsWorkflowCompleted() {
		t.Fatal("workflow did not complete")
	}
	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("workflow returned an error: %v", err)
	}

	t.Logf("the workflow asked to post:\n%s", posted.Text)

	if posted.Text == "" {
		t.Fatal("the workflow never called PostMessage")
	}
	if !strings.Contains(posted.Text, "6/5678") {
		t.Error("the message should mention the NOTAM id")
	}
	if !strings.Contains(posted.Text, "In effect now") {
		t.Error("a TFR already in force should say so")
	}
	if posted.ReplyTo != 0 {
		t.Errorf("the first message is the thread root, so ReplyTo should be 0, got %d", posted.ReplyTo)
	}
}

// If the activity fails, the workflow should surface the error rather than
// swallowing it. This is what `if err != nil { return err }` buys you.
func TestTFRLifecycleWorkflowActivityFailure(t *testing.T) {
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()

	env.RegisterActivityWithOptions(
		func(_ context.Context, _ activities.PostMessageInput) (*activities.PostMessageOutput, error) {
			return nil, errors.New("telegram is down")
		},
		activity.RegisterOptions{Name: "PostMessage"})

	tfr := loadTFR(t, "detail_6_5678_wildfire.xml", faa.ListEntry{NotamID: "6/5678"})

	env.ExecuteWorkflow(TFRLifecycleWorkflow, LifecycleInput{
		NotamID:  tfr.NotamID,
		Snapshot: activities.TFRSnapshot{TFR: tfr, FingerPrint: tfr.Fingerprint()},
	})

	if !env.IsWorkflowCompleted() {
		t.Fatal("workflow did not complete")
	}
	err := env.GetWorkflowError()
	if err == nil {
		t.Fatal("expected the workflow to fail when the activity does")
	}
	t.Logf("workflow failed as expected: %v", err)
}

// loadTFR parses a fixture from the faa package's testdata directory.
func loadTFR(t *testing.T, name string, entry faa.ListEntry) *faa.TFR {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "faa", "testdata", name))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	tfr, err := faa.ParseDetail(data, entry)
	if err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	return tfr
}
