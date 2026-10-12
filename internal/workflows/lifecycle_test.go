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

// recorder stands in for the PostMessage activity. It keeps every message in
// order and hands back incrementing ids, so a test can check both the sequence
// and the reply threading.
type recorder struct {
	posted []activities.PostMessageInput
	nextID int64
}

func newRecorder() *recorder {
	return &recorder{nextID: 1000}
}

// register installs the recorder under the same name the workflow asks for.
// That string is how Temporal resolves activities, not the Go function identity
// — which is exactly what lets a test substitute this for the real one.
func (r *recorder) register(env *testsuite.TestWorkflowEnvironment) {
	env.RegisterActivityWithOptions(
		func(_ context.Context, in activities.PostMessageInput) (*activities.PostMessageOutput, error) {
			r.posted = append(r.posted, in)
			r.nextID++
			return &activities.PostMessageOutput{MessageID: r.nextID}, nil
		},
		activity.RegisterOptions{Name: "PostMessage"})
}

func (r *recorder) count() int {
	return len(r.posted)
}

func (r *recorder) countContaining(sub string) int {
	n := 0
	for _, p := range r.posted {
		if strings.Contains(p.Text, sub) {
			n++
		}
	}
	return n
}

// --- the full happy path ---------------------------------------------------

// A TFR with both a start and an end time should produce three messages:
// the announcement, then ACTIVE at its start, then ENDED at its expiry.
//
// The fixture runs 2026-10-03 17:00Z to 23:30Z. The clock starts five days
// earlier, so five days and six and a half hours pass in microseconds.
func TestLifecycleFullHappyPath(t *testing.T) {
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()

	rec := newRecorder()
	rec.register(env)

	tfr := loadTFR(t, "detail_6_1234_football.xml", faa.ListEntry{
		NotamID: "6/1234", Type: "SECURITY", Facility: "ZDV", State: "CO",
		Description: "Folsom Field Stadium, Boulder, CO, Saturday, October 3, 2026 UTC",
	})

	startClock := tfr.Start.Add(-5 * 24 * time.Hour)
	env.SetStartTime(startClock)

	// A minute BEFORE the start time: only the announcement should exist. This
	// is the assertion that proves the workflow really waited.
	env.RegisterDelayedCallback(func() {
		if rec.count() != 1 {
			t.Errorf("a minute before the start: %d messages, want 1", rec.count())
		}
	}, tfr.Start.Sub(startClock)-time.Minute)

	// A minute AFTER the start time: ACTIVE has gone out, ENDED has not.
	env.RegisterDelayedCallback(func() {
		if rec.countContaining("TFR now ACTIVE") != 1 {
			t.Errorf("a minute after the start: ACTIVE count = %d, want 1",
				rec.countContaining("TFR now ACTIVE"))
		}
		if rec.countContaining("TFR ended") != 0 {
			t.Error("a minute after the start: it is far too early for ENDED")
		}
	}, tfr.Start.Sub(startClock)+time.Minute)

	env.ExecuteWorkflow(TFRLifecycleWorkflow, lifecycleInput(tfr))

	if !env.IsWorkflowCompleted() {
		t.Fatal("workflow did not complete")
	}
	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("workflow returned an error: %v", err)
	}

	if rec.count() != 3 {
		t.Fatalf("got %d messages, want 3 (announcement, ACTIVE, ENDED)", rec.count())
	}

	// Order.
	if !strings.Contains(rec.posted[0].Text, "New TFR") {
		t.Errorf("message 1 should be the announcement:\n%s", rec.posted[0].Text)
	}
	if !strings.Contains(rec.posted[1].Text, "TFR now ACTIVE") {
		t.Errorf("message 2 should be ACTIVE:\n%s", rec.posted[1].Text)
	}
	if !strings.Contains(rec.posted[2].Text, "TFR ended") {
		t.Errorf("message 3 should be ENDED:\n%s", rec.posted[2].Text)
	}

	// Threading: the root is not a reply, both follow-ups reply to it.
	if rec.posted[0].ReplyTo != 0 {
		t.Errorf("the announcement is the thread root, ReplyTo should be 0, got %d",
			rec.posted[0].ReplyTo)
	}
	for i, p := range rec.posted[1:] {
		if p.ReplyTo != 1001 {
			t.Errorf("follow-up %d replied to %d, want the root id 1001", i+1, p.ReplyTo)
		}
	}

	for i, p := range rec.posted {
		t.Logf("message %d (reply_to %d):\n%s", i+1, p.ReplyTo, p.Text)
	}
}

// --- cancellation before the start ----------------------------------------

// The game is called off. The TFR drops out of the FAA list before kickoff, so
// the workflow posts "cancelled" and must never claim it went active.
func TestLifecycleRemovedBeforeStart(t *testing.T) {
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()

	rec := newRecorder()
	rec.register(env)

	tfr := loadTFR(t, "detail_6_1234_football.xml", faa.ListEntry{
		NotamID: "6/1234", Type: "SECURITY", Facility: "ZDV", State: "CO",
		Description: "Folsom Field Stadium, Boulder, CO, Saturday, October 3, 2026 UTC",
	})

	startClock := tfr.Start.Add(-5 * 24 * time.Hour)
	env.SetStartTime(startClock)

	// Two days in — still three days before kickoff — the FAA drops it.
	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow(SignalRemoved, RemovalInfo{
			Reason: "no longer present in the FAA TFR list",
		})
	}, 2*24*time.Hour)

	env.ExecuteWorkflow(TFRLifecycleWorkflow, lifecycleInput(tfr))

	if !env.IsWorkflowCompleted() {
		t.Fatal("workflow did not complete")
	}
	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("workflow returned an error: %v", err)
	}

	if rec.countContaining("TFR now ACTIVE") != 0 {
		t.Error("a TFR removed before its start must never be announced as active")
	}
	if rec.countContaining("TFR cancelled") != 1 {
		t.Errorf("want exactly one cancellation message, got %d",
			rec.countContaining("TFR cancelled"))
	}
	if rec.countContaining("TFR ended") != 0 {
		t.Error("a cancellation is not an ending")
	}

	for i, p := range rec.posted {
		t.Logf("message %d (reply_to %d):\n%s", i+1, p.ReplyTo, p.Text)
	}
}

// --- the permanent TFR -----------------------------------------------------

// A wildfire filed "until further notice" has End == nil. It must arm no expiry
// timer at all, stay open indefinitely, and close only when the FAA drops it.
//
// Liveness is proved by signalling it at three weeks and seeing it respond — a
// workflow that had wrongly completed could not.
func TestLifecyclePermanentTFRWaitsForRemoval(t *testing.T) {
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()

	rec := newRecorder()
	rec.register(env)

	tfr := loadTFR(t, "detail_6_5678_wildfire.xml", faa.ListEntry{
		NotamID: "6/5678", Type: "HAZARDS", Facility: "ZDV", State: "CO",
		Description: "15NM W of Fort Collins, CO, Tuesday, September 22, 2026 UTC",
	})

	if tfr.HasEnd() {
		t.Fatal("fixture should have no end time; the whole test depends on it")
	}

	// A week after it started: already burning when we first see it.
	env.SetStartTime(tfr.Start.Add(7 * 24 * time.Hour))

	// Two weeks of silence. An already-active TFR has no transition to report,
	// so there must be no second message.
	env.RegisterDelayedCallback(func() {
		if rec.count() != 1 {
			t.Errorf("after two weeks: %d messages, want 1", rec.count())
		}
	}, 14*24*time.Hour)

	// Three weeks in, the fire is out and the NOTAM is withdrawn.
	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow(SignalRemoved, RemovalInfo{Reason: "fire contained"})
	}, 21*24*time.Hour)

	env.ExecuteWorkflow(TFRLifecycleWorkflow, lifecycleInput(tfr))

	if !env.IsWorkflowCompleted() {
		t.Fatal("workflow did not complete even after the removal signal")
	}
	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("workflow returned an error: %v", err)
	}

	if rec.count() != 2 {
		t.Fatalf("got %d messages, want 2 (announcement and cancellation)", rec.count())
	}
	if !strings.Contains(rec.posted[0].Text, "In effect now") {
		t.Errorf("an already-active TFR should say so:\n%s", rec.posted[0].Text)
	}
	if rec.countContaining("TFR now ACTIVE") != 0 {
		t.Error("an already-active TFR has no transition to report, so no ACTIVE message")
	}
	if rec.countContaining("TFR cancelled") != 1 {
		t.Error("want a cancellation message after the removal signal")
	}
	if rec.posted[1].ReplyTo != 1001 {
		t.Errorf("the closing message replied to %d, want the root id 1001",
			rec.posted[1].ReplyTo)
	}
}

// --- failure handling ------------------------------------------------------

// If the activity fails, the workflow should surface the error rather than
// swallowing it. This is what `if err != nil { return err }` buys you.
func TestLifecycleActivityFailure(t *testing.T) {
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()

	env.RegisterActivityWithOptions(
		func(_ context.Context, _ activities.PostMessageInput) (*activities.PostMessageOutput, error) {
			return nil, errors.New("telegram is down")
		},
		activity.RegisterOptions{Name: "PostMessage"})

	tfr := loadTFR(t, "detail_6_5678_wildfire.xml", faa.ListEntry{NotamID: "6/5678"})

	env.ExecuteWorkflow(TFRLifecycleWorkflow, lifecycleInput(tfr))

	if !env.IsWorkflowCompleted() {
		t.Fatal("workflow did not complete")
	}
	err := env.GetWorkflowError()
	if err == nil {
		t.Fatal("expected the workflow to fail when the activity does")
	}
	t.Logf("workflow failed as expected: %v", err)
}

// --- cancelled after start of TFR ------------------------------------------

// A TFR with a start time, gets actived but gets cancelled BEFORE the end
// time. Should produce three messages:
// the announcement, then ACTIVE at its start, then CANCELLED
//
// Ex: Game ended earlier than expected for some reason
// The fixture/TFR runs 2026-10-03 17:00Z to 23:30Z but cancells at 19:30Z.
// The clock starts five days earlier, so five days and two and half hours
// pass in microseconds.
func TestLifecycleRemovedAfterStart(t *testing.T) {
	// Initalized environment
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()

	rec := newRecorder()
	rec.register(env)

	// Football fixture, initalized 5 days before the start (same as happy path)
	tfr := loadTFR(t, "detail_6_1234_football.xml", faa.ListEntry{
		NotamID: "6/1234", Type: "SECURITY", Facility: "ZDV", State: "CO",
		Description: "Folsom Field Stadium, Boulder, CO, Saturday, October 3, 2026 UTC",
	})

	startClock := tfr.Start.Add(-5 * 24 * time.Hour)
	env.SetStartTime(startClock)

	t.Logf("startClock 	= %s", startClock)
	t.Logf("tfr.Start  	= %s", tfr.Start)
	t.Logf("gap					= %s", tfr.Start.Sub(startClock))
	t.Logf("tfr.Start.Sub(startClock)-time.Minute = %s", tfr.Start.Sub(startClock)-time.Minute)

	// A minute BEFORE the start time: only the announcement should exist. This
	// is the assertion that proves the workflow really waited.
	env.RegisterDelayedCallback(func() {
		if rec.count() != 1 { //  One minute before the start time
			t.Errorf("a minute before the start: %d messages, want 1", rec.count())
		}
	}, tfr.Start.Sub(startClock)-time.Minute) // The `-time.Minute` just removes one min from the start time

	// Let the start timer fire normally so ACTIVE gets posted

	// A minute AFTER the start time: ACTIVE has gone out, ENDED has not and CANCELLED has not.
	// So ACTIVE is out but nothing has closed it yet
	env.RegisterDelayedCallback(func() {
		if rec.countContaining("TFR now ACTIVE") != 1 {
			t.Errorf("a minute after the start: ACTIVE count = %d, want 1",
				rec.countContaining("TFR now ACTIVE"))
		}
		if rec.countContaining("TFR ended") != 0 {
			t.Errorf("a minute after the start: it is far too early for ENDED")
		}
		if rec.countContaining("TFR cancelled") != 0 {
			t.Errorf("a minute after the start: assume game is still going and hasn't been cancelled mid game")
		}
	}, tfr.Start.Sub(startClock)+time.Minute) // one minute after start of TFR

	// Signal removal at some part AFTER the start but BEFORE the end of the
	// 6h30m expiry time. Let's say 2 and half hours later
	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow(SignalRemoved, RemovalInfo{
			Reason: "TFR was cancelled (no longer present in FAA TFR list)",
		})
	}, tfr.Start.Sub(startClock)+2*time.Hour+30*time.Minute) // 2.5 hours after start of TFR

	// Set up workflow and look for errors
	env.ExecuteWorkflow(TFRLifecycleWorkflow, lifecycleInput(tfr))

	if !env.IsWorkflowCompleted() {
		t.Fatalf("workflow did not complete")
	}
	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("workflow returned an error: %v", err)
	}

	// Assert three message: NEW -> ACTIVE -> **CANCELLED**
	if rec.countContaining("TFR now ACTIVE") != 1 {
		t.Error("This cancelled TFR after the start time should have been announced as active")
	}
	if rec.countContaining("TFR cancelled") != 1 {
		t.Errorf("want exactly one cancelled message, got %d",
			rec.countContaining("TFR cancelled"))
	}

	// Assert no "TFR ended", since the timer lost the race
	if rec.countContaining("TFR ended") != 0 {
		t.Errorf("a cancellation is not an ending")
	}

	// Threading: the root is not a reply, both follow-ups reply to it.
	if rec.posted[0].ReplyTo != 0 {
		t.Errorf("the announcement is the thread root, ReplyTo should be 0, got %d",
			rec.posted[0].ReplyTo)
	}
	for i, p := range rec.posted[1:] {
		if p.ReplyTo != 1001 {
			t.Errorf("follow up %d replied to %d, want the root id 1001", i+1, p.ReplyTo)
		}
	}

	// Extra outputs to look during debuggin
	for i, p := range rec.posted {
		t.Logf("message %d (reply_to %d: \n %s)", i+1, p.ReplyTo, p.Text)
	}
}

// Test cases for sync scenarios

// If wse sysnc with an identical TFR fingerprint, then no message should be sent.
// Using a football game that was created a few days ahead,
// check again before the game starts to make sure there hasnt been another
// announcement
func TestWaitSyncIdenticalFingerprint(t *testing.T) {
	// Initalize
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()

	rec := newRecorder()
	rec.register(env)

	tfr := loadTFR(t, "detail_6_1234_football.xml", faa.ListEntry{
		NotamID: "6/1234", Type: "SECURITY", Facility: "ZDV", State: "CO",
		Description: "Folsom Field Stadium, Boulder, CO, Saturday, October 3, 2026 UTC",
	})

	// Start TFR
	startClock := tfr.Start.Add(-5 * 24 * time.Hour) // Initalized/created the tfr 5 days before the start time
	env.SetStartTime(startClock)

	// The snapshot the workflow started wiht. Signalling THIS back is what
	// the poller does every five minutes when nothing has changed
	originalActivity := activities.TFRSnapshot{
		TFR:         tfr,
		FingerPrint: tfr.Fingerprint(),
	}

	// Two days in, well before the kickoff: the poller says hello.
	clockOffset := 2 * 24 * time.Hour

	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow(SignalSync, originalActivity)
	}, clockOffset)

	// A minute later: nothing should changed.
	env.RegisterDelayedCallback(func() {
		// Error if the count isnt 1 (should only be when the football
		//  tfr was created/init)
		if rec.count() != 1 {
			t.Errorf("after an identical sync: %d messages, want 1", rec.count())
		}
		// The only message should be
		if rec.countContaining("TFR updated") != 0 {
			t.Error("an identical sync must not post an update")
		}
	}, clockOffset+time.Minute)

	env.ExecuteWorkflow(TFRLifecycleWorkflow, lifecycleInput(tfr))

	// The sync changed nothing, so this is the normal three.
	if rec.count() != 3 {
		t.Fatalf("got %d messages want 3 (New, ACTIVE, ENDED)", rec.count())
	}
	if rec.countContaining("TFR updated") != 0 {
		t.Error("no update should ever have been posted")
	}
}

// The wildfire grew some time burning so the shape
// (therefore the fingerprint) is different
func TestWaitSyncChangedFingerprint(t *testing.T) {
	// Initalize
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()

	rec := newRecorder()
	rec.register(env)

	entry := faa.ListEntry{
		NotamID: "6/5678", Type: "HAZARDS", Facility: "ZDV", State: "CO",
		Description: "15NM W of Fort Collins, CO, Tuesday, September 22, 2026 UTC",
	}

	tfr := loadTFR(t, "detail_6_5678_wildfire.xml", entry)

	if tfr.HasEnd() {
		t.Fatal("fixture should have no end time; the whole test depends on it")
	}

	// Start TFR

	// A week after it started: already burning when we first see it.
	alreadyBurningFor := 7 * 24 * time.Hour
	env.SetStartTime(tfr.Start.Add(alreadyBurningFor))

	// Two weeks of silence. An already-active TFR has no transition to report,
	// so there must be no second message.
	twoWeeksIntoWorkflow := 14 * 24 * time.Hour // 21 days into time already burning

	env.RegisterDelayedCallback(func() {
		if rec.count() != 1 {
			t.Errorf("after two weeks: %d messages, want 1", rec.count())
		}
	}, twoWeeksIntoWorkflow)

	// Two weeks + 1 day after the fire started, it spreaded
	amended := loadTFR(t, "detail_6_5678_wildfire.xml", entry)
	amended.Areas[0].Shapes[0].RadiusNM = 12 // Fire grew

	// a sync signal carries a whole TFRSnapshot, not a small struct
	twoWeeksAndOneDayIntoWorkflow := twoWeeksIntoWorkflow + 24*time.Hour
	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow(SignalSync, activities.TFRSnapshot{
			TFR:         amended,
			FingerPrint: amended.Fingerprint(),
		})
	}, twoWeeksAndOneDayIntoWorkflow) // 2 weeks and 1 day of buring the fire grew

	// Two weeks + 1 day + 1 minute later, there should be an "updated" message sent
	env.RegisterDelayedCallback(func() {
		// Error if the count is not 2 ( should be for the announcement and update)
		if rec.count() != 2 {
			t.Errorf("after the fire grew, the fingerprinted changed so update message should be sent: %d messages, want 2", rec.count())
		}
		// Want 1 TFR updated and said grewf
		if rec.countContaining("grew") == 0 {
			t.Error("the update should say the area grew; " +
				"an empty 'What changed' line means Changes() diffed the TFR against itself")
		}

	}, twoWeeksAndOneDayIntoWorkflow+time.Minute)

	// Three weeks in: the fire is contained and the NOTAM is withdrawn
	threeWeeksIntoWorkflow := 21 * 24 * time.Hour
	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow(SignalRemoved, RemovalInfo{Reason: "fire contained"})
	}, threeWeeksIntoWorkflow)

	// Run TFR
	env.ExecuteWorkflow(TFRLifecycleWorkflow, lifecycleInput(tfr))

	// Error checks for after TFR completed

	if !env.IsWorkflowCompleted() {
		t.Fatal("workflow did not complete even after the removal signal")
	}
	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("workflow returned an error: %v", err)
	}

	if rec.count() != 3 {
		t.Fatalf("got %d messages, want 3 (announcement, updated cancellation)", rec.count())
	}

	if !strings.Contains(rec.posted[0].Text, "In effect now") {
		t.Errorf("an already-active TFR should say so:\n%s", rec.posted[0].Text)
	}

	if rec.countContaining("TFR now ACTIVE") != 0 {
		t.Error("an already-active TFR has no transition to report, so no ACTIVE message")
	}
	if rec.countContaining("TFR cancelled") != 1 {
		t.Error("want a cancellation message after the removal signal")
	}

	if rec.posted[0].ReplyTo != 0 {
		t.Errorf("the announcement is the thread root, ReplyTo should be 0, got %d",
			rec.posted[0].ReplyTo)
	}
	for i, p := range rec.posted[1:] {
		if p.ReplyTo != 1001 {
			t.Errorf("follow-up %d replied to %d, want the root id 1001", i+1, p.ReplyTo)
		}
	}
	if rec.countContaining("grew") == 0 {
		t.Error("the update should say the area grew; an empty 'What changed' " +
			"line means Changes() diffed the TFR against itself")
	}
	if rec.countContaining("TFR ended") != 0 {
		t.Error("the wildfire has no end time, so no timer exists and " +
			"'TFR ended' is unreachable")
	}

}

// #TODO: TestWaitSyncAddEndTimeToPermanentTFR
// Add end time of wildfire TFR

// --- helpers ---------------------------------------------------------------

// lifecycleInput builds the workflow input for a parsed fixture.
func lifecycleInput(tfr *faa.TFR) LifecycleInput {
	return LifecycleInput{
		NotamID: tfr.NotamID,
		Snapshot: activities.TFRSnapshot{
			TFR:         tfr,
			FingerPrint: tfr.Fingerprint(),
		},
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
