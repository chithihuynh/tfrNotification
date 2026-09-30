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

// A TFR that has not started yet should be announced immediately, then go quiet
// until its start time, then post a second message as a reply to the first.
//
// The fixture starts on 2026-10-03. This test sets the simulated clock five days
// earlier and skips forward — so five days of waiting happen in microseconds.
func TestTFRLifecycleWorkflowSleepsUntilActive(t *testing.T) {
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()

	// Record every message, in order, and hand back incrementing ids so the
	// threading can be checked.
	var posted []activities.PostMessageInput
	nextID := int64(1000)

	env.RegisterActivityWithOptions(
		func(_ context.Context, in activities.PostMessageInput) (*activities.PostMessageOutput, error) {
			posted = append(posted, in)
			nextID++
			return &activities.PostMessageOutput{MessageID: nextID}, nil
		},
		activity.RegisterOptions{Name: "PostMessage"})

	tfr := loadTFR(t, "detail_6_1234_football.xml", faa.ListEntry{
		NotamID: "6/1234", Type: "SECURITY", Facility: "ZDV", State: "CO",
		Description: "Folsom Field Stadium, Boulder, CO, Saturday, October 3, 2026 UTC",
	})

	// Five days before kickoff, which is when the FAA typically files these.
	startClock := tfr.Start.Add(-5 * 24 * time.Hour)
	env.SetStartTime(startClock)

	// A minute BEFORE the start time: only the announcement should exist. This
	// is the assertion that proves the workflow actually waited rather than
	// racing straight through.
	env.RegisterDelayedCallback(func() {
		if len(posted) != 1 {
			t.Errorf("a minute before the start time: %d messages, want 1", len(posted))
		}
	}, tfr.Start.Sub(startClock)-time.Minute)

	env.ExecuteWorkflow(TFRLifecycleWorkflow, LifecycleInput{
		NotamID: tfr.NotamID,
		Snapshot: activities.TFRSnapshot{
			TFR:         tfr,
			FingerPrint: tfr.Fingerprint(),
		},
	})

	if !env.IsWorkflowCompleted() {
		t.Fatal("workflow did not complete")
	}
	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("workflow returned an error: %v", err)
	}

	if len(posted) != 2 {
		t.Fatalf("got %d messages, want 2 (the announcement and the ACTIVE follow-up)", len(posted))
	}

	// Order.
	if !strings.Contains(posted[0].Text, "New TFR") {
		t.Errorf("first message should be the announcement, got:\n%s", posted[0].Text)
	}
	if !strings.Contains(posted[1].Text, "TFR now ACTIVE") {
		t.Errorf("second message should be the ACTIVE follow-up, got:\n%s", posted[1].Text)
	}

	// The announcement should say the TFR is still in the future, not in force.
	if !strings.Contains(posted[0].Text, "Starts:") {
		t.Errorf("a pending TFR's announcement should have a Starts: line, got:\n%s", posted[0].Text)
	}
	if strings.Contains(posted[0].Text, "In effect now") {
		t.Errorf("a pending TFR should not claim to be in effect:\n%s", posted[0].Text)
	}

	// Threading: the root is not a reply, the follow-up replies to it.
	if posted[0].ReplyTo != 0 {
		t.Errorf("the announcement is the thread root, so ReplyTo should be 0, got %d", posted[0].ReplyTo)
	}
	if posted[1].ReplyTo != 1001 {
		t.Errorf("the follow-up replied to %d, want the root message id 1001", posted[1].ReplyTo)
	}

	t.Logf("message 1:\n%s", posted[0].Text)
	t.Logf("message 2 (reply to %d):\n%s", posted[1].ReplyTo, posted[1].Text)
}

// The mirror case: a TFR already in force when first seen gets the announcement
// and NOTHING else, because the announcement already said "In effect now".
// This is the bug from the Part 4 exercise.
func TestTFRLifecycleWorkflowAlreadyActivePostsOnce(t *testing.T) {
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()

	var posted []activities.PostMessageInput
	nextID := int64(1000)

	env.RegisterActivityWithOptions(
		func(_ context.Context, in activities.PostMessageInput) (*activities.PostMessageOutput, error) {
			posted = append(posted, in)
			nextID++
			return &activities.PostMessageOutput{MessageID: nextID}, nil
		},
		activity.RegisterOptions{Name: "PostMessage"})

	tfr := loadTFR(t, "detail_6_5678_wildfire.xml", faa.ListEntry{
		NotamID: "6/5678", Type: "HAZARDS", Facility: "ZDV", State: "CO",
		Description: "15NM W of Fort Collins, CO, Tuesday, September 22, 2026 UTC",
	})

	// A week after it started: already burning when we first see it.
	env.SetStartTime(tfr.Start.Add(7 * 24 * time.Hour))

	env.ExecuteWorkflow(TFRLifecycleWorkflow, LifecycleInput{
		NotamID: tfr.NotamID,
		Snapshot: activities.TFRSnapshot{
			TFR:         tfr,
			FingerPrint: tfr.Fingerprint(),
		},
	})

	if !env.IsWorkflowCompleted() {
		t.Fatal("workflow did not complete")
	}
	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("workflow returned an error: %v", err)
	}

	if len(posted) != 1 {
		t.Fatalf("got %d messages, want exactly 1 — an already-active TFR has no "+
			"transition to report, so it must not get a separate ACTIVE message", len(posted))
	}
	if !strings.Contains(posted[0].Text, "In effect now") {
		t.Errorf("an already-active TFR should say so:\n%s", posted[0].Text)
	}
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
