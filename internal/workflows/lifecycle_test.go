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
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"

	"github.com/chithihuynh/tfrNotification/internal/activities"
	"github.com/chithihuynh/tfrNotification/internal/faa"
)

// Workflows are tested with testsuite, which runs them in-process with a
// simulated clock. No Temporal server, no worker, no network.
//
//	go test -v ./internal/workflows/

// recorder stands in for the activities a lifecycle workflow calls. It keeps
// every message in order and hands back incrementing ids, so a test can check
// both the sequence and the reply threading.
//
// It also answers the region check. A test double here has to BEHAVE on the way
// in — the workflow branches on what it says — as well as RECORD on the way out.
type recorder struct {
	posted []activities.PostMessageInput
	nextID int64

	// regionAnswer is what the stubbed CheckRegion returns.
	//
	// Its zero value is false, like any bool, which would make every amendment
	// test assert a departure. newRecorder sets it to true instead,
	// so every test written before the check existed keeps its original
	// meaning: an amendment that stays in the region.
	regionAnswer bool

	// regionErr, when set, makes CheckRegion fail instead of answering. The
	// workflow is supposed to keep tracking in that case.
	regionErr error

	// regionCalls is every TFR the workflow asked about, in order. It lets a
	// test assert the check happened at all, and that it was asked about the
	// AMENDED shapes rather than the original ones.
	regionCalls []*faa.TFR

	// onRegionCheck, when set, runs inside the stubbed CheckRegion before it
	// answers. It lets a test make something happen WHILE the workflow is busy
	// handling an amendment, such as a signal arriving part-way through.
	onRegionCheck func()
}

func newRecorder() *recorder {
	return &recorder{
		nextID: 1000,

		// Not the zero value. Fail-open is the workflow's behaviour on an
		// ERROR; a stub defaulting to false would instead make every existing
		// amendment test assert a departure.
		regionAnswer: true,
	}
}

// register installs the recorder under the same names the workflow asks for.
// Those strings are how Temporal resolves activities, not the Go function
// identity — which is exactly what lets a test substitute these for the real
// ones.
func (r *recorder) register(env *testsuite.TestWorkflowEnvironment) {
	env.RegisterActivityWithOptions(
		func(_ context.Context, in activities.PostMessageInput) (*activities.PostMessageOutput, error) {
			r.posted = append(r.posted, in)
			r.nextID++
			return &activities.PostMessageOutput{MessageID: r.nextID}, nil
		},
		activity.RegisterOptions{Name: activities.PostMessageName})

	env.RegisterActivityWithOptions(
		func(_ context.Context, in activities.CheckRegionInput) (*activities.CheckRegionOutput, error) {
			// Recorded BEFORE the error check, so a failing check still counts
			// as "the workflow did ask".
			r.regionCalls = append(r.regionCalls, in.TFR)

			// Anything the test wants to happen mid-amendment.
			if r.onRegionCheck != nil {
				r.onRegionCheck()
			}

			if r.regionErr != nil {
				return nil, r.regionErr
			}

			return &activities.CheckRegionOutput{
				InRegion: r.regionAnswer,
				Reason:   "stub",
			}, nil
		},
		activity.RegisterOptions{Name: activities.CheckRegionName})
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

// --- a postponed start ------------------------------------------------------

// The game is postponed a day. Two days after the announcement the FAA amends
// the TFR: start and end both move 24 hours later. The workflow must say so
// when the amendment arrives, and must NOT announce the TFR as active at the
// original kickoff, only at the new one.
//
// Counting messages cannot catch this. The broken order (ACTIVE early, then a
// late UPDATED) has the same four messages as the right one, so the checks are
// timed.
func TestLifecyclePostponedStart(t *testing.T) {
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()

	rec := newRecorder()
	rec.register(env)

	entry := faa.ListEntry{
		NotamID: "6/1234", Type: "SECURITY", Facility: "ZDV", State: "CO",
		Description: "Folsom Field Stadium, Boulder, CO, Saturday, October 3, 2026 UTC",
	}

	tfr := loadTFR(t, "detail_6_1234_football.xml", entry)

	// The postponed TFR: a FRESH copy of the fixture, so Changes() compares two
	// different values, with start and end both moved 24 hours later.
	const postponedBy = 24 * time.Hour

	postponed := loadTFR(t, "detail_6_1234_football.xml", entry)
	postponed.Start = tfr.Start.Add(postponedBy)
	newEnd := tfr.End.Add(postponedBy)
	postponed.End = &newEnd

	// The premise. If the fingerprints matched, the sync guard would discard
	// the amendment as "no change" and the test would prove nothing.
	if postponed.Fingerprint() == tfr.Fingerprint() {
		t.Fatal("moving the start and end must change the fingerprint")
	}

	// The clock starts five days before the ORIGINAL kickoff.
	startClock := tfr.Start.Add(-5 * 24 * time.Hour)
	env.SetStartTime(startClock)

	// Every moment this test cares about, as an offset from startClock.
	amendedAt := 2 * 24 * time.Hour
	originalKickoff := tfr.Start.Sub(startClock)
	newKickoff := postponed.Start.Sub(startClock)

	// Day 2: the amendment arrives.
	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow(activities.SignalSync, activities.TFRSnapshot{
			TFR:         postponed,
			FingerPrint: postponed.Fingerprint(),
		})
	}, amendedAt)

	// Check 1, a minute after the amendment: it has been acknowledged.
	env.RegisterDelayedCallback(func() {
		if got := rec.countContaining("TFR updated"); got != 1 {
			t.Errorf("a minute after the amendment: %d UPDATED messages, want 1. "+
				"Zero means the start-wait never read the sync", got)
		}
	}, amendedAt+time.Minute)

	// Check 2, a minute after the ORIGINAL kickoff: NOT active. This is the
	// assertion the test exists for.
	env.RegisterDelayedCallback(func() {
		if got := rec.countContaining("TFR now ACTIVE"); got != 0 {
			t.Errorf("a minute after the ORIGINAL kickoff: ACTIVE count = %d, want 0. "+
				"The start had been moved a day later", got)
		}
	}, originalKickoff+time.Minute)

	// Check 3, a minute after the NEW kickoff: active, not yet ended.
	env.RegisterDelayedCallback(func() {
		if got := rec.countContaining("TFR now ACTIVE"); got != 1 {
			t.Errorf("a minute after the NEW kickoff: ACTIVE count = %d, want 1", got)
		}
		if rec.countContaining("TFR ended") != 0 {
			t.Error("a minute after the NEW kickoff: it is far too early for ENDED")
		}
	}, newKickoff+time.Minute)

	env.ExecuteWorkflow(TFRLifecycleWorkflow, lifecycleInput(tfr))

	if !env.IsWorkflowCompleted() {
		t.Fatal("workflow did not complete")
	}
	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("workflow returned an error: %v", err)
	}

	// Check 4: the whole story, in order.
	want := []string{"New TFR", "TFR updated", "TFR now ACTIVE", "TFR ended"}

	if rec.count() != len(want) {
		t.Fatalf("got %d messages, want %d (%s)",
			rec.count(), len(want), strings.Join(want, ", "))
	}

	for i, w := range want {
		if !strings.Contains(rec.posted[i].Text, w) {
			t.Errorf("message %d should be %q:\n%s", i+1, w, rec.posted[i].Text)
		}
	}

	// The update names what changed.
	if rec.countContaining("start time changed") != 1 {
		t.Error("the update should say the start time changed")
	}

	// Every follow-up threads under the announcement.
	for i, p := range rec.posted[1:] {
		if p.ReplyTo != 1001 {
			t.Errorf("follow-up %d replied to %d, want the root id 1001",
				i+1, p.ReplyTo)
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
		env.SignalWorkflow(activities.SignalRemoved, activities.RemovalInfo{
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
		env.SignalWorkflow(activities.SignalRemoved, activities.RemovalInfo{Reason: "fire contained"})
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
		env.SignalWorkflow(activities.SignalRemoved, activities.RemovalInfo{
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
		env.SignalWorkflow(activities.SignalSync, originalActivity)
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
		env.SignalWorkflow(activities.SignalSync, activities.TFRSnapshot{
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
		env.SignalWorkflow(activities.SignalRemoved, activities.RemovalInfo{Reason: "fire contained"})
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

// --- amended out of the region --------------------------------------------

// A wildfire is contained and the FAA amends the TFR down to a circle that no
// longer reaches the region. The workflow should post the departure message,
// must NOT also post "TFR updated", and must complete — it has stopped
// tracking this TFR for good.
//
// Note what decides the outcome: rec.regionAnswer, not the geometry. The radius
// change is only there so the fingerprint differs and the amendment gets past
// the "sync carries no change" guard. The region verdict comes from the stubbed
// activity, which is the whole point of Part 9 — the workflow never computes it.
func TestWaitSyncAmendedOutOfRegion(t *testing.T) {
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()

	rec := newRecorder()
	rec.register(env)

	entry := faa.ListEntry{
		NotamID: "6/5678", Type: "HAZARDS", Facility: "ZDV", State: "CO",
		Description: "15NM W of Fort Collins, CO, Tuesday, September 22, 2026 UTC",
	}

	tfr := loadTFR(t, "detail_6_5678_wildfire.xml", entry)

	// Premise. With no end time there is no end timer, so the ONLY way this
	// workflow can complete is the departure. A fixture with an end time would
	// let the timer finish it and the test would pass for the wrong reason.
	if tfr.HasEnd() {
		t.Fatal("fixture should have no end time; the whole test depends on it")
	}

	// A week in: already burning when we first see it, so there is no ACTIVE
	// transition to report and the announcement is the only message.
	alreadyBurningFor := 7 * 24 * time.Hour
	env.SetStartTime(tfr.Start.Add(alreadyBurningFor))

	// The amended TFR. A different radius means a different fingerprint.
	amended := loadTFR(t, "detail_6_5678_wildfire.xml", entry)
	amended.Areas[0].Shapes[0].RadiusNM = 3

	twoDaysIn := 2 * 24 * time.Hour

	env.RegisterDelayedCallback(func() {
		// Premise: nothing but the announcement so far. Without this, a bug
		// that posted early would still leave the counts below looking right.
		if rec.count() != 1 {
			t.Errorf("before the amendment: %d messages, want 1", rec.count())
		}

		// Set here rather than at the top of the test to make the timing
		// explicit: no region check happens until an amendment arrives, so
		// before this moment the stub's answer is never consulted.
		rec.regionAnswer = false

		env.SignalWorkflow(activities.SignalSync, activities.TFRSnapshot{
			TFR:         amended,
			FingerPrint: amended.Fingerprint(),
		})
	}, twoDaysIn)

	env.ExecuteWorkflow(TFRLifecycleWorkflow, lifecycleInput(tfr))

	// --- it stopped, cleanly ---------------------------------------------

	if !env.IsWorkflowCompleted() {
		t.Fatal("workflow did not complete; a departure should end it")
	}
	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("workflow returned an error: %v", err)
	}

	// --- it said the right thing, once ------------------------------------

	if rec.count() != 2 {
		t.Fatalf("got %d messages, want 2 (New, out of area)", rec.count())
	}
	if rec.countContaining("no longer affects") != 1 {
		t.Error("want exactly one 'no longer affects' message")
	}
	if rec.countContaining("TFR updated") != 0 {
		t.Error("a departure must not also post 'TFR updated'; " +
			"the check has to run BEFORE the update post, not after")
	}
	if rec.countContaining("TFR ended") != 0 {
		t.Error("a departed TFR has no end to announce")
	}
	if rec.countContaining("What changed") != 1 {
		t.Error("the departure message should carry the reason; " +
			"it is the reader's only message about this amendment")
	}

	// --- it asked about the AMENDED shapes --------------------------------

	if len(rec.regionCalls) != 1 {
		t.Fatalf("CheckRegion called %d times, want 1", len(rec.regionCalls))
	}
	if got := rec.regionCalls[0].Areas[0].Shapes[0].RadiusNM; got != 3 {
		t.Errorf("CheckRegion was asked about radius %v, want 3 — "+
			"it must be handed the amendment, not the original snapshot", got)
	}
}

// --- the region check itself fails ----------------------------------------

// The region check is broken — a missing registration, an unreadable polygon
// file, a panic in the geometry. The workflow must NOT treat "no answer" as
// "it left": it posts the update as usual and keeps tracking, because the one
// unrecoverable mistake is going silent on a restriction that is still there.
//
// It must also not FAIL. Returning the error from wait() would propagate up and
// end the workflow, which stops the tracking just as surely as a false answer.
func TestWaitSyncRegionCheckFailsKeepsTracking(t *testing.T) {
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()

	rec := newRecorder()

	// Every CheckRegion call fails. Three attempts, then the workflow gives up
	// on the check — which is only possible because stillInRegion caps the
	// retries. With s.actx's unlimited default this test would hang.
	rec.regionErr = errors.New("region polygon unreadable")

	rec.register(env)

	entry := faa.ListEntry{
		NotamID: "6/5678", Type: "HAZARDS", Facility: "ZDV", State: "CO",
		Description: "15NM W of Fort Collins, CO, Tuesday, September 22, 2026 UTC",
	}

	tfr := loadTFR(t, "detail_6_5678_wildfire.xml", entry)

	// Premise. No end time means no end timer, so nothing but a signal can
	// finish this workflow — and the removal below is the only one that will.
	if tfr.HasEnd() {
		t.Fatal("fixture should have no end time; the whole test depends on it")
	}

	alreadyBurningFor := 7 * 24 * time.Hour
	env.SetStartTime(tfr.Start.Add(alreadyBurningFor))

	// The fire grows. A different radius means a different fingerprint, so this
	// reaches the region check rather than being screened out.
	amended := loadTFR(t, "detail_6_5678_wildfire.xml", entry)
	amended.Areas[0].Shapes[0].RadiusNM = 12

	twoDaysIn := 2 * 24 * time.Hour

	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow(activities.SignalSync, activities.TFRSnapshot{
			TFR:         amended,
			FingerPrint: amended.Fingerprint(),
		})
	}, twoDaysIn)

	// An hour later the update should be out and the workflow still alive.
	env.RegisterDelayedCallback(func() {
		if rec.countContaining("TFR updated") != 1 {
			t.Errorf("a failed region check must not suppress the update: "+
				"%d 'TFR updated' messages, want 1", rec.countContaining("TFR updated"))
		}
		if rec.countContaining("no longer affects") != 0 {
			t.Error("a failed region check must not be read as a departure")
		}
	}, twoDaysIn+time.Hour)

	// The fire is contained and the NOTAM is withdrawn. This is the workflow's
	// only way out, so reaching it at all proves it was still tracking.
	threeDaysIn := 3 * 24 * time.Hour
	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow(activities.SignalRemoved,
			activities.RemovalInfo{Reason: "no longer on the FAA list"})
	}, threeDaysIn)

	env.ExecuteWorkflow(TFRLifecycleWorkflow, lifecycleInput(tfr))

	// --- it survived the failure -----------------------------------------

	if !env.IsWorkflowCompleted() {
		t.Fatal("workflow did not complete")
	}
	// The important one. A broken region check is a logged warning, not a
	// failed workflow.
	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("a failed region check must not fail the workflow: %v", err)
	}

	// --- it kept tracking to the end -------------------------------------

	if rec.count() != 3 {
		t.Fatalf("got %d messages, want 3 (New, updated, cancelled)", rec.count())
	}
	if rec.countContaining("TFR cancelled") != 1 {
		t.Error("the workflow should still have been listening for the removal")
	}
	if rec.countContaining("no longer affects") != 0 {
		t.Error("a failed region check must never post a departure")
	}

	// It did ask — recorded before the stub's error, so a failure still counts.
	//
	// Three, not one: the stub records every ATTEMPT, and stillInRegion caps
	// retries at three. That makes this assertion do double duty — it also
	// pins the retry policy down. Remove MaximumAttempts and the activity
	// retries without limit, which does not fail here, it HANGS until the test
	// environment's own timeout.
	if len(rec.regionCalls) != 3 {
		t.Errorf("CheckRegion attempted %d times, want 3 (the retry cap)",
			len(rec.regionCalls))
	}
}

// A wildfire TFR is filed with no end time. Part way through, the FAA amends it
// to publish one. The workflow must arm a timer it did not have before, and
// close out with "ended" rather than "cancelled".
//
// This is the test that needs no removal signal. The amendment supplies the
// workflow's own way out, which is the point: a wait that can be rebuilt from
// new information.
func TestWaitSyncAddEndTime(t *testing.T) {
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

	// Wildfire TFRs are effective within minutes of being issued, so one is
	// always already active by the time a poll finds it. A week makes that
	// unambiguous.
	workflowStart := tfr.Start.Add(7 * 24 * time.Hour)
	env.SetStartTime(workflowStart)

	// Offsets from the workflow's start, not from when the fire began.
	const (
		quietCheck = 14 * 24 * time.Hour // nothing should have happened yet
		amendAt    = 15 * 24 * time.Hour // the FAA publishes an end date
		newEndAt   = 21 * 24 * time.Hour // six days after the amendment
	)

	// An already-active TFR has no start transition to report, so the
	// announcement should be the only message so far.
	env.RegisterDelayedCallback(func() {
		if rec.count() != 1 {
			t.Errorf("two weeks in: %d messages, want 1", rec.count())
		}
		if rec.countContaining("TFR updated") != 0 {
			t.Error("no sync has been sent yet, so no update is possible")
		}
	}, quietCheck)

	// The amended TFR must be a SEPARATE object from the one the workflow
	// holds. Mutating the shared pointer would leave Changes() diffing the TFR
	// against itself, and the "What changed" line would come out empty.
	amended := loadTFR(t, "detail_6_5678_wildfire.xml", entry)

	newEnd := workflowStart.Add(newEndAt)
	amended.End = &newEnd

	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow(activities.SignalSync, activities.TFRSnapshot{
			TFR:         amended,
			FingerPrint: amended.Fingerprint(),
		})
	}, amendAt)

	// A minute after the amendment: the update is out, nothing has closed the
	// TFR yet. The minute matters — two callbacks at the same offset have no
	// guaranteed order, so this could otherwise run before the signal lands.
	env.RegisterDelayedCallback(func() {
		if rec.count() != 2 {
			t.Errorf("just after the amendment: %d messages, want 2", rec.count())
		}
		if rec.countContaining("TFR updated") == 0 {
			t.Error("adding an end time is a real change and should post an update")
		}
	}, amendAt+time.Minute)

	// No removal signal. The timer armed by the amendment is what ends this.
	env.ExecuteWorkflow(TFRLifecycleWorkflow, lifecycleInput(tfr))

	if !env.IsWorkflowCompleted() {
		t.Fatal("the amendment armed a timer at +21d, so the workflow should have " +
			"ended on its own without any removal signal")
	}
	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("workflow returned an error: %v", err)
	}

	if rec.count() != 3 {
		t.Fatalf("got %d messages, want 3 (announcement, updated, ended)", rec.count())
	}

	// --- what should have happened ---------------------------------------

	if !strings.Contains(rec.posted[0].Text, "End time: unknown") {
		t.Errorf("the TFR had no end time when announced, so the message should "+
			"say so:\n%s", rec.posted[0].Text)
	}
	if rec.countContaining("TFR updated") != 1 {
		t.Error("want exactly one update message")
	}
	if rec.countContaining("TFR ended") != 1 {
		t.Error("the amended end time was reached, so the TFR ended normally")
	}

	// The announcement is the thread root; both follow-ups hang off it rather
	// than off each other.
	if rec.posted[0].ReplyTo != 0 {
		t.Errorf("the announcement is the thread root, got ReplyTo %d",
			rec.posted[0].ReplyTo)
	}
	for i, p := range rec.posted[1:] {
		if p.ReplyTo != 1001 {
			t.Errorf("follow-up %d replied to %d, want the root id 1001", i+1, p.ReplyTo)
		}
	}

	// --- what should NOT have happened ------------------------------------

	if rec.countContaining("TFR cancelled") != 0 {
		t.Error("this TFR expired at its amended end time. A cancellation here " +
			"means the sync never reached the workflow, leaving a removal signal " +
			"as the only way out")
	}
	if rec.countContaining("TFR now ACTIVE") != 0 {
		t.Error("an already-active TFR has no start transition to report")
	}

	// Proves Changes() compared two distinct TFRs. Every other assertion above
	// would still pass with an empty diff.
	if rec.countContaining("an end time was added") == 0 {
		t.Error("the update should name what changed; an empty 'What changed' " +
			"line means Changes() diffed the TFR against itself")
	}

	for i, p := range rec.posted {
		t.Logf("message %d (reply_to %d):\n%s", i+1, p.ReplyTo, p.Text)
	}
}

// --- an amendment that reverts to an earlier state -------------------------

// The FAA may amend a TFR back to a shape it held before. Each amendment is
// still a distinct event and deserves its own message, so the post key must
// count amendments rather than hash their content: a content hash repeats when
// content repeats, and the repeated key would suppress the message.
//
// Three amendments, the first and third identical. All three must be posted.
func TestWaitSyncRevertedAmendment(t *testing.T) {
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()

	rec := newRecorder()
	rec.register(env)

	entry := faa.ListEntry{
		NotamID: "6/5678", Type: "HAZARDS", Facility: "ZDV", State: "CO",
		Description: "15NM W of Fort Collins, CO, Tuesday, September 22, 2026 UTC",
	}

	tfr := loadTFR(t, "detail_6_5678_wildfire.xml", entry)

	// withRadius loads a FRESH copy of the fixture at a given radius. A fresh
	// copy per amendment is essential: handing the workflow the same pointer it
	// already holds would make Changes() diff a TFR against itself.
	withRadius := func(nm float64) *faa.TFR {
		amended := loadTFR(t, "detail_6_5678_wildfire.xml", entry)
		amended.Areas[0].Shapes[0].RadiusNM = nm
		return amended
	}

	grown := withRadius(12)
	shrunk := withRadius(5)
	grownAgain := withRadius(12)

	// The premise of the test. If these two differed, the reverted-key
	// collision could not arise and the test would prove nothing.
	if grown.Fingerprint() != grownAgain.Fingerprint() {
		t.Fatal("amendments 1 and 3 must have identical fingerprints for this " +
			"test to exercise the collision")
	}
	if shrunk.Fingerprint() == grown.Fingerprint() {
		t.Fatal("amendment 2 must differ, or the sync guard discards it")
	}

	// Already burning when first seen, so there is no ACTIVE transition.
	env.SetStartTime(tfr.Start.Add(7 * 24 * time.Hour))

	const (
		grewAt      = 5 * 24 * time.Hour
		shrankAt    = 7 * 24 * time.Hour
		grewAgainAt = 9 * 24 * time.Hour
		withdrawnAt = 11 * 24 * time.Hour
	)

	sync := func(amended *faa.TFR) func() {
		return func() {
			env.SignalWorkflow(activities.SignalSync, activities.TFRSnapshot{
				TFR:         amended,
				FingerPrint: amended.Fingerprint(),
			})
		}
	}

	env.RegisterDelayedCallback(sync(grown), grewAt)
	env.RegisterDelayedCallback(sync(shrunk), shrankAt)
	env.RegisterDelayedCallback(sync(grownAgain), grewAgainAt)

	// Mid-flight: two amendments posted, the third not yet sent.
	env.RegisterDelayedCallback(func() {
		if rec.count() != 3 {
			t.Errorf("after two amendments: %d messages, want 3", rec.count())
		}
	}, shrankAt+time.Minute)

	// No end time on this fixture, so a removal is the only way out.
	env.RegisterDelayedCallback(func() {
		env.SignalWorkflow(activities.SignalRemoved, activities.RemovalInfo{Reason: "fire contained"})
	}, withdrawnAt)

	env.ExecuteWorkflow(TFRLifecycleWorkflow, lifecycleInput(tfr))

	if err := env.GetWorkflowError(); err != nil {
		t.Fatalf("workflow returned an error: %v", err)
	}

	// --- the assertion this test exists for ------------------------------
	if rec.countContaining("TFR updated") != 3 {
		t.Errorf("got %d update messages, want 3. A missing third update means "+
			"the post key repeated for the reverted amendment, so the message "+
			"was treated as one already sent",
			rec.countContaining("TFR updated"))
	}

	if rec.count() != 5 {
		t.Fatalf("got %d messages, want 5 (announcement, 3 updates, cancelled)",
			rec.count())
	}

	// --- each amendment said the right thing ------------------------------
	if rec.countContaining("area grew from 5 to 12 NM radius") != 2 {
		t.Error("amendments 1 and 3 both grew the area from 5 to 12 NM")
	}
	if rec.countContaining("area shrank from 12 to 5 NM radius") != 1 {
		t.Error("amendment 2 shrank the area from 12 to 5 NM")
	}

	// All four follow-ups thread under the announcement.
	for i, p := range rec.posted[1:] {
		if p.ReplyTo != 1001 {
			t.Errorf("follow-up %d replied to %d, want the root id 1001", i+1, p.ReplyTo)
		}
	}

	for i, p := range rec.posted {
		t.Logf("message %d (reply_to %d, key %q):\n%s",
			i+1, p.ReplyTo, p.IdempotencyKey, p.Text)
	}

}

// --- across a run boundary -------------------------------------------------

// A long-lived TFR hands over to a fresh run with ContinueAsNew, carrying its
// story on a note. Every test before this one ran inside a single run, so none
// of them could see what the note forgets.
//
// The story: announced at 5 NM, amended to 12 and then 20, hand-over, then
// amended back to 12 and removed. Across both runs there must be exactly one
// announcement, three updates and one cancellation, all threaded under the
// announcement. The third update must describe 20 -> 12, which proves run 2
// started from the CURRENT snapshot and not the original one.
func TestLifecycleContinueAsNew(t *testing.T) {
	// One recorder for both runs. It stands in for one Telegram channel, so
	// message ids carry on across the boundary as they would in real life.
	rec := newRecorder()

	entry := faa.ListEntry{
		NotamID: "6/5678", Type: "HAZARDS", Facility: "ZDV", State: "CO",
		Description: "15NM W of Fort Collins, CO, Tuesday, September 22, 2026 UTC",
	}

	tfr := loadTFR(t, "detail_6_5678_wildfire.xml", entry)

	// A FRESH copy of the fixture per amendment, as in the reverted-amendment
	// test, so Changes() never diffs a TFR against itself.
	withRadius := func(nm float64) *faa.TFR {
		amended := loadTFR(t, "detail_6_5678_wildfire.xml", entry)
		amended.Areas[0].Shapes[0].RadiusNM = nm
		return amended
	}

	snapshotOf := func(amended *faa.TFR) activities.TFRSnapshot {
		return activities.TFRSnapshot{
			TFR:         amended,
			FingerPrint: amended.Fingerprint(),
		}
	}

	// The premise. "Shrank from 20 to 12" only proves the snapshot was
	// carried if the ORIGINAL radius is something other than 20.
	if r := tfr.Areas[0].Shapes[0].RadiusNM; r != 5 {
		t.Fatalf("fixture radius is %v NM; this test assumes it starts at 5", r)
	}

	// ===== Run 1: announce, two amendments, hand over =======================

	var suite1 testsuite.WorkflowTestSuite
	env1 := suite1.NewTestWorkflowEnvironment()
	rec.register(env1)

	// Already burning when first seen, so there is no ACTIVE transition.
	env1.SetStartTime(tfr.Start.Add(7 * 24 * time.Hour))

	// Day 1: the first amendment.
	env1.RegisterDelayedCallback(func() {
		env1.SignalWorkflow(activities.SignalSync, snapshotOf(withRadius(12)))
	}, 1*24*time.Hour)

	// Day 2: the second amendment. 20 NM is the state run 1 hands over in.
	env1.RegisterDelayedCallback(func() {
		env1.SignalWorkflow(activities.SignalSync, snapshotOf(withRadius(20)))
	}, 2*24*time.Hour)

	// Day 3: the server says the history is getting long. The gate is only
	// asked at the top of the loop, so an unchanged sync (still 20 NM) wakes
	// wait() and lets the loop go round to ask it.
	env1.RegisterDelayedCallback(func() {
		env1.SetContinueAsNewSuggested(true)
		env1.SignalWorkflow(activities.SignalSync, snapshotOf(withRadius(20)))
	}, 3*24*time.Hour)

	env1.ExecuteWorkflow(TFRLifecycleWorkflow, lifecycleInput(tfr))

	// Fails the test unless run 1 handed over to the lifecycle workflow.
	note := noteFrom(t, env1.GetWorkflowError())

	// --- checkpoint: what run 1 posted, and what it wrote on the note ---------
	//
	// If the final assertions fail, these say which side of the boundary
	// the problem is on.

	if rec.count() != 3 {
		t.Fatalf("run 1 posted %d messages, want 3 (announcement, 2 updates)",
			rec.count())
	}

	if note.Continued == nil {
		t.Fatal("the note has no Continued section, so run 2 would think it " +
			"is a first run and announce again")
	}

	if note.Continued.Amendments != 2 {
		t.Errorf("note carries amendments = %d, want 2",
			note.Continued.Amendments)
	}

	if note.Continued.RootMessageID != 1001 {
		t.Errorf("note carries root message id %d, want the announcement's 1001",
			note.Continued.RootMessageID)
	}

	for _, key := range []string{"new", "updated:1", "updated:2"} {
		if _, ok := note.Continued.PostedSteps[key]; !ok {
			t.Errorf("note's postedSteps is missing %q", key)
		}
	}

	if r := note.Snapshot.TFR.Areas[0].Shapes[0].RadiusNM; r != 20 {
		t.Errorf("note carries a %v NM snapshot, want the current 20 NM", r)
	}

	// ===== Run 2: start from the note, one more amendment, removal ==========

	var suite2 testsuite.WorkflowTestSuite
	env2 := suite2.NewTestWorkflowEnvironment()
	rec.register(env2)

	// Run 2 begins where run 1 left off in time: 7 days, plus 3 days of run 1.
	env2.SetStartTime(tfr.Start.Add(10 * 24 * time.Hour))

	// Day 1 of run 2: the third amendment, back down to 12 NM.
	env2.RegisterDelayedCallback(func() {
		env2.SignalWorkflow(activities.SignalSync, snapshotOf(withRadius(12)))
	}, 1*24*time.Hour)

	// Day 2 of run 2: no end time on this fixture, so a removal is the way out.
	env2.RegisterDelayedCallback(func() {
		env2.SignalWorkflow(activities.SignalRemoved,
			activities.RemovalInfo{Reason: "fire contained"})
	}, 2*24*time.Hour)

	// The note IS the input. This is the step Temporal performs for real.
	env2.ExecuteWorkflow(TFRLifecycleWorkflow, note)

	if err := env2.GetWorkflowError(); err != nil {
		t.Fatalf("run 2 returned an error: %v", err)
	}

	// --- the assertions this test exists for --------------------------------

	// The camera bug: reset amendments, and the third update reuses
	// "updated:1", finds it already posted, and is silently dropped.
	if got := rec.countContaining("TFR updated"); got != 3 {
		t.Errorf("got %d update messages across both runs, want 3. A missing "+
			"third means run 2 reused an old post key: amendments was not "+
			"carried alongside postedSteps", got)
	}

	// The snapshot: run 2 must diff against 20 NM, the state it inherited.
	if rec.countContaining("area shrank from 20 to 12 NM radius") != 1 {
		t.Error("want exactly one update reading 'shrank from 20 to 12'. " +
			"None at all means it was dropped (see the update count above). " +
			"'grew from 5 to 12' instead would mean run 2 started from the " +
			"ORIGINAL snapshot rather than the current one")
	}

	// Steps 1 and 2 must never run again in a continued run.
	if got := rec.countContaining("New TFR"); got != 1 {
		t.Errorf("got %d announcements, want 1: a continued run must not "+
			"announce again", got)
	}

	if rec.count() != 5 {
		t.Fatalf("got %d messages across both runs, want 5 "+
			"(announcement, 3 updates, cancelled)", rec.count())
	}

	// Every follow-up, in both runs, threads under the one announcement.
	for i, p := range rec.posted[1:] {
		if p.ReplyTo != 1001 {
			t.Errorf("follow-up %d replied to %d, want the root id 1001",
				i+1, p.ReplyTo)
		}
	}

	// The post keys, in order. Same workflow id across both runs, so the
	// prefix is the same; only the step part matters here.
	wantKeys := []string{":new", ":updated:1", ":updated:2", ":updated:3", ":cancelled"}
	for i, want := range wantKeys {
		if got := rec.posted[i].IdempotencyKey; !strings.HasSuffix(got, want) {
			t.Errorf("message %d has key %q, want one ending %q", i+1, got, want)
		}
	}

	for i, p := range rec.posted {
		t.Logf("message %d (reply_to %d, key %q):\n%s",
			i+1, p.ReplyTo, p.IdempotencyKey, p.Text)
	}
}

// --- the doormat: no hand-over while a signal is waiting -------------------

// readyToContinue asks two questions. TestLifecycleContinueAsNew only ever
// reaches it with an empty mailbox, so the second one, "is anything still
// waiting?", has never been tested.
//
// Here two syncs arrive together: an unchanged one, then a real amendment. The
// workflow reads the first, and the server is suggesting a hand-over, but the
// amendment is still in the mailbox. The run must handle it BEFORE handing
// over. Handing over first would leave the amendment behind in the old run's
// history, never posted.
func TestLifecycleContinueAsNewHandlesWaitingSignalsFirst(t *testing.T) {
	rec := newRecorder()

	entry := faa.ListEntry{
		NotamID: "6/5678", Type: "HAZARDS", Facility: "ZDV", State: "CO",
		Description: "15NM W of Fort Collins, CO, Tuesday, September 22, 2026 UTC",
	}

	tfr := loadTFR(t, "detail_6_5678_wildfire.xml", entry)

	// The sync the poller sends when nothing has changed.
	unchanged := activities.TFRSnapshot{
		TFR:         tfr,
		FingerPrint: tfr.Fingerprint(),
	}

	// A real amendment: a FRESH copy of the fixture, grown from 5 to 12 NM.
	grown := loadTFR(t, "detail_6_5678_wildfire.xml", entry)
	grown.Areas[0].Shapes[0].RadiusNM = 12

	amended := activities.TFRSnapshot{
		TFR:         grown,
		FingerPrint: grown.Fingerprint(),
	}

	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()
	rec.register(env)

	// Already burning when first seen, so there is no ACTIVE transition.
	env.SetStartTime(tfr.Start.Add(7 * 24 * time.Hour))

	// Day 1: the server suggests a hand-over, and two syncs arrive together.
	env.RegisterDelayedCallback(func() {
		env.SetContinueAsNewSuggested(true)

		// Step 1: the unchanged sync goes into the mailbox WITHOUT waking
		// the workflow...
		env.SignalWorkflowSkippingWorkflowTask(activities.SignalSync, unchanged)

		// Step 2: ...and the amendment goes in behind it, and wakes it. Both
		// are now waiting, in this order.
		env.SignalWorkflow(activities.SignalSync, amended)
	}, 24*time.Hour)

	env.ExecuteWorkflow(TFRLifecycleWorkflow, lifecycleInput(tfr))

	// The run must still hand over, just not until the mailbox is empty.
	note := noteFrom(t, env.GetWorkflowError())

	if note.Continued == nil {
		t.Fatal("the note has no Continued section")
	}

	// --- the assertions this test exists for --------------------------------

	// The amendment was handled in THIS run, before the hand-over.
	if got := rec.countContaining("TFR updated"); got != 1 {
		t.Errorf("got %d updates before the hand-over, want 1. Zero means the "+
			"run handed over with the amendment still in its mailbox, and lost it",
			got)
	}

	// ...and it reached the note.
	if note.Continued.Amendments != 1 {
		t.Errorf("note carries amendments = %d, want 1", note.Continued.Amendments)
	}

	if _, ok := note.Continued.PostedSteps["updated:1"]; !ok {
		t.Error("note's postedSteps is missing \"updated:1\"")
	}

	if r := note.Snapshot.TFR.Areas[0].Shapes[0].RadiusNM; r != 12 {
		t.Errorf("note carries a %v NM snapshot, want 12. 5 means the amendment "+
			"never reached the snapshot before the hand-over", r)
	}

	for i, p := range rec.posted {
		t.Logf("message %d (reply_to %d, key %q):\n%s",
			i+1, p.ReplyTo, p.IdempotencyKey, p.Text)
	}
}

// --- the doormat: a removal that arrives mid-amendment ---------------------

// The other half of the doormat check. A removal waiting at the gate must end
// the workflow with CANCELLED, not be left behind by a hand-over.
//
// Setting this up needs care. If a sync and a removal are both waiting when
// wait() looks, the selector takes the removal first (it checks its branches
// in the order they were added, and removedCh comes before syncCh), so the
// workflow ends without ever reaching the gate. The removal has to arrive
// AFTER wait() has picked up the sync: here, while the region check for an
// amendment is running.
func TestLifecycleContinueAsNewEndsOnWaitingRemoval(t *testing.T) {
	rec := newRecorder()

	entry := faa.ListEntry{
		NotamID: "6/5678", Type: "HAZARDS", Facility: "ZDV", State: "CO",
		Description: "15NM W of Fort Collins, CO, Tuesday, September 22, 2026 UTC",
	}

	tfr := loadTFR(t, "detail_6_5678_wildfire.xml", entry)

	// A real amendment: a FRESH copy of the fixture, grown from 5 to 12 NM.
	grown := loadTFR(t, "detail_6_5678_wildfire.xml", entry)
	grown.Areas[0].Shapes[0].RadiusNM = 12

	amended := activities.TFRSnapshot{
		TFR:         grown,
		FingerPrint: grown.Fingerprint(),
	}

	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()
	rec.register(env)

	// Already burning when first seen, so there is no ACTIVE transition.
	env.SetStartTime(tfr.Start.Add(7 * 24 * time.Hour))

	// The removal arrives while the amendment's region check is running. It
	// goes into the mailbox without waking the workflow, which is busy anyway.
	rec.onRegionCheck = func() {
		env.SignalWorkflowSkippingWorkflowTask(activities.SignalRemoved,
			activities.RemovalInfo{Reason: "fire contained"})
	}

	// Day 1: the server suggests a hand-over, and the amendment arrives.
	env.RegisterDelayedCallback(func() {
		env.SetContinueAsNewSuggested(true)
		env.SignalWorkflow(activities.SignalSync, amended)
	}, 24*time.Hour)

	env.ExecuteWorkflow(TFRLifecycleWorkflow, lifecycleInput(tfr))

	// The premise: the removal really did arrive mid-amendment.
	if len(rec.regionCalls) != 1 {
		t.Fatalf("the region check ran %d times, want 1; the removal may never "+
			"have been sent", len(rec.regionCalls))
	}

	// --- the assertion this test exists for --------------------------------

	// The workflow must have FINISHED, not handed over.
	err := env.GetWorkflowError()

	var canErr *workflow.ContinueAsNewError
	if errors.As(err, &canErr) {
		t.Fatal("the run handed over with a removal still in its mailbox. The " +
			"removal stays behind in the old run's history, and the new run " +
			"goes on tracking a TFR that is gone")
	}
	if err != nil {
		t.Fatalf("workflow returned an error: %v", err)
	}

	// The whole story: announced, amended, cancelled.
	want := []string{"New TFR", "TFR updated", "TFR cancelled"}

	if rec.count() != len(want) {
		t.Fatalf("got %d messages, want %d (%s)",
			rec.count(), len(want), strings.Join(want, ", "))
	}

	for i, w := range want {
		if !strings.Contains(rec.posted[i].Text, w) {
			t.Errorf("message %d should be %q:\n%s", i+1, w, rec.posted[i].Text)
		}
	}

	for i, p := range rec.posted {
		t.Logf("message %d (reply_to %d, key %q):\n%s",
			i+1, p.ReplyTo, p.IdempotencyKey, p.Text)
	}
}

// --- the count: a hand-over after exactly continueAsNewAfterSyncs syncs ----

// The other trigger. Every other ContinueAsNew test opens the gate with the
// server's hint, so the count has never been what opened it.
//
// A wildfire that never changes, synced every five minutes the way the poller
// does, must hand over on exactly the continueAsNewAfterSyncs-th sync: not one
// before, and without the server saying anything.
func TestLifecycleContinueAsNewAfterSyncLimit(t *testing.T) {
	rec := newRecorder()

	entry := faa.ListEntry{
		NotamID: "6/5678", Type: "HAZARDS", Facility: "ZDV", State: "CO",
		Description: "15NM W of Fort Collins, CO, Tuesday, September 22, 2026 UTC",
	}

	tfr := loadTFR(t, "detail_6_5678_wildfire.xml", entry)

	// The sync the poller sends when nothing has changed.
	unchanged := activities.TFRSnapshot{
		TFR:         tfr,
		FingerPrint: tfr.Fingerprint(),
	}

	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()
	rec.register(env)

	// Already burning when first seen, so there is no ACTIVE transition.
	env.SetStartTime(tfr.Start.Add(7 * 24 * time.Hour))

	const pollEvery = 5 * time.Minute

	// Step 1: one unchanged sync per poll, continueAsNewAfterSyncs of them,
	// counted as each one is sent. Nothing here calls
	// SetContinueAsNewSuggested: the count alone must open the gate.
	//
	// The test environment stops firing callbacks the moment the workflow
	// ends, so `delivered` finishes as exactly the number of syncs it took to
	// hand over. A check scheduled for a moment AFTER an early hand-over would
	// simply never run.
	delivered := 0

	for i := 1; i <= continueAsNewAfterSyncs; i++ {
		env.RegisterDelayedCallback(func() {
			delivered++
			env.SignalWorkflow(activities.SignalSync, unchanged)
		}, time.Duration(i)*pollEvery)
	}

	env.ExecuteWorkflow(TFRLifecycleWorkflow, lifecycleInput(tfr))

	// --- the assertions this test exists for --------------------------------

	// Fails the test unless the run handed over.
	note := noteFrom(t, env.GetWorkflowError())

	if note.Continued == nil {
		t.Fatal("the note has no Continued section")
	}

	// Exactly the limit: not one early, and not one late (a late hand-over
	// never happens at all; the test environment times out instead).
	if delivered != continueAsNewAfterSyncs {
		t.Errorf("handed over after %d syncs, want exactly %d",
			delivered, continueAsNewAfterSyncs)
	}

	// Nothing changed, so nothing but the announcement was ever posted...
	if rec.count() != 1 {
		t.Errorf("got %d messages, want 1 (the announcement). %d unchanged "+
			"syncs must post nothing", rec.count(), continueAsNewAfterSyncs)
	}

	// ...and the note says so.
	if note.Continued.Amendments != 0 {
		t.Errorf("note carries amendments = %d, want 0", note.Continued.Amendments)
	}

	if _, ok := note.Continued.PostedSteps["new"]; !ok {
		t.Error("note's postedSteps is missing \"new\"")
	}
}

// --- helpers -------------------------------------------------------------

// lifecycleInput builds the workflow input for a parsed fixture.
func lifecycleInput(tfr *faa.TFR) activities.LifecycleInput {
	return activities.LifecycleInput{
		NotamID: tfr.NotamID,
		Snapshot: activities.TFRSnapshot{
			TFR:         tfr,
			FingerPrint: tfr.Fingerprint(),
		},
	}
}

// noteFrom reads the note a run handed over with ContinueAsNew: the input its
// successor would be started with.
//
// The test environment does not start the next run itself. It stops, and
// reports the hand-over as the workflow's error (a ContinueAsNewError inside a
// WorkflowExecutionError) with the note encoded inside it. This digs the note
// out and decodes it, the same way Temporal does before calling the workflow
// function again.
func noteFrom(t *testing.T, err error) activities.LifecycleInput {
	t.Helper()

	// Step 1: the run must actually have handed over. Any other ending (nil,
	// or a real failure) means the gate never opened.
	var canErr *workflow.ContinueAsNewError
	if !errors.As(err, &canErr) {
		t.Fatalf("the run should have continued as new, but ended with: %v", err)
	}

	// Step 2: it must hand over to the same workflow type, by its registered
	// name. Handing over to any other name would start a different workflow.
	if canErr.WorkflowType.Name != activities.LifecycleWorkflowType {
		t.Fatalf("continued as %q, want %q",
			canErr.WorkflowType.Name, activities.LifecycleWorkflowType)
	}

	// Step 3: decode the note from its payloads, with the same converter the
	// test environment uses unless told otherwise.
	var note activities.LifecycleInput
	dc := converter.GetDefaultDataConverter()
	if err := dc.FromPayloads(canErr.Input, &note); err != nil {
		t.Fatalf("decode the note: %v", err)
	}

	return note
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
