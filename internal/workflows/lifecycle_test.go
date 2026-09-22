package workflows

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"

	"github.com/chithihuynh/tfrNotification/internal/activities"
	"github.com/chithihuynh/tfrNotification/internal/faa"
	"github.com/chithihuynh/tfrNotification/internal/telegram"
)

// --- test scaffolding ------------------------------------------------------

// postRecorder captures what the workflow asked to publish, so tests can assert
// content, ordering and threading.
type postRecorder struct {
	mu     sync.Mutex
	posts  []recordedPost
	nextID int64
}

type recordedPost struct {
	Text    string
	ReplyTo int64
	Key     string
	ID      int64
}

func newRecorder() *postRecorder { return &postRecorder{nextID: 500} }

func (r *postRecorder) record(in activities.PostMessageInput) *activities.PostMessageOutput {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.nextID++
	r.posts = append(r.posts, recordedPost{
		Text: in.Text, ReplyTo: in.ReplyTo, Key: in.IdempotencyKey, ID: r.nextID,
	})
	return &activities.PostMessageOutput{MessageID: r.nextID}
}

func (r *postRecorder) all() []recordedPost {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]recordedPost, len(r.posts))
	copy(out, r.posts)
	return out
}

func (r *postRecorder) texts() []string {
	var out []string
	for _, p := range r.all() {
		out = append(out, p.Text)
	}
	return out
}

func (r *postRecorder) countContaining(sub string) int {
	n := 0
	for _, p := range r.all() {
		if strings.Contains(p.Text, sub) {
			n++
		}
	}
	return n
}

func loadFixture(t *testing.T, name string, entry faa.ListEntry) *faa.TFR {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "faa", "testdata", name))
	require.NoError(t, err)
	tfr, err := faa.ParseDetail(data, entry)
	require.NoError(t, err)
	return tfr
}

func snapshot(tfr *faa.TFR) activities.TFRSnapshot {
	return activities.TFRSnapshot{TFR: tfr, Fingerprint: tfr.Fingerprint()}
}

// --- suite -----------------------------------------------------------------

type LifecycleSuite struct {
	suite.Suite
	testsuite.WorkflowTestSuite

	env *testsuite.TestWorkflowEnvironment
	rec *postRecorder

	// regionOverlaps is what the stubbed CheckRegion activity returns. Tests
	// set it before executing the workflow.
	regionOverlaps bool
}

func TestLifecycleSuite(t *testing.T) {
	suite.Run(t, new(LifecycleSuite))
}

func (s *LifecycleSuite) SetupTest() {
	s.env = s.NewTestWorkflowEnvironment()
	s.rec = newRecorder()
	s.regionOverlaps = true

	s.env.RegisterWorkflowWithOptions(TFRLifecycleWorkflow,
		workflow.RegisterOptions{Name: activities.LifecycleWorkflowType})

	// Stub activities are registered as real functions rather than testify
	// mocks: the signatures are then checked by the compiler, and the workflow
	// exercises the same serialisation path it would in production.
	s.env.RegisterActivityWithOptions(
		func(_ context.Context, in activities.PostMessageInput) (*activities.PostMessageOutput, error) {
			return s.rec.record(in), nil
		},
		activity.RegisterOptions{Name: activities.PostMessageName})

	s.env.RegisterActivityWithOptions(
		func(_ context.Context, _ activities.CheckRegionInput) (*activities.CheckRegionOutput, error) {
			return &activities.CheckRegionOutput{Overlaps: s.regionOverlaps}, nil
		},
		activity.RegisterOptions{Name: activities.CheckRegionName})
}

func (s *LifecycleSuite) wildfire() *faa.TFR {
	return loadFixture(s.T(), "detail_6_5678_wildfire.xml", faa.ListEntry{
		NotamID: "6/5678", Type: "HAZARDS", Facility: "ZDV", State: "CO",
		Description: "15NM W of Fort Collins, CO, Tuesday, September 22, 2026 UTC",
	})
}

func (s *LifecycleSuite) football() *faa.TFR {
	return loadFixture(s.T(), "detail_6_1234_football.xml", faa.ListEntry{
		NotamID: "6/1234", Type: "SECURITY", Facility: "ZDV", State: "CO",
		Description: "Folsom Field Stadium, Boulder, CO, Saturday, October 3, 2026 UTC",
	})
}

func (s *LifecycleSuite) run(tfr *faa.TFR, in activities.LifecycleInput) {
	if in.NotamID == "" {
		in.NotamID = tfr.NotamID
	}
	if in.Snapshot.TFR == nil {
		in.Snapshot = snapshot(tfr)
	}
	s.env.ExecuteWorkflow(activities.LifecycleWorkflowType, in)
}

// --- wildfire: already active, no end time --------------------------------

// A wildfire TFR that is already in effect announces itself immediately, posts
// no separate "ACTIVE" message, and stays open for weeks.
//
// Liveness is proved by signalling it at day 21 and seeing it respond: a
// workflow that had wrongly completed could not.
func (s *LifecycleSuite) TestWildfireAnnouncesImmediatelyAndStaysOpen() {
	tfr := s.wildfire()
	s.env.SetStartTime(tfr.Start.Add(time.Hour)) // already in effect

	// Two weeks in, nothing further should have been posted.
	s.env.RegisterDelayedCallback(func() {
		s.Equal(1, len(s.rec.all()),
			"a permanent TFR should post nothing after its announcement")
	}, 14*24*time.Hour)

	// Three weeks in, it must still be alive to receive this.
	s.env.RegisterDelayedCallback(func() {
		s.env.SignalWorkflow(activities.SignalRemoved,
			activities.RemovedSignal{Reason: "no longer present in the FAA TFR list"})
	}, 21*24*time.Hour)

	s.run(tfr, activities.LifecycleInput{})

	s.True(s.env.IsWorkflowCompleted(),
		"the workflow should have completed only after the day-21 removal signal")
	s.NoError(s.env.GetWorkflowError())

	posts := s.rec.all()
	s.Require().Len(posts, 2,
		"expected only the announcement and the closing message: a TFR already "+
			"in effect when announced has no ACTIVE transition to report")

	s.Contains(posts[0].Text, "New TFR")
	s.Contains(posts[0].Text, "In effect now")
	s.Contains(posts[0].Text, "End time: unknown")
	s.Zero(posts[0].ReplyTo, "the root message must not be a reply")

	s.Zero(s.rec.countContaining("TFR now ACTIVE"),
		"an already-active TFR must not get a separate ACTIVE message")
	s.Contains(posts[1].Text, "TFR cancelled")
	s.Equal(posts[0].ID, posts[1].ReplyTo, "the closing message must reply to the root")
}

// A modification signal posts an update as a reply to the root.
func (s *LifecycleSuite) TestWildfireModificationPostsUpdate() {
	tfr := s.wildfire()
	s.env.SetStartTime(tfr.Start.Add(time.Hour))

	grown := s.wildfire()
	grown.Areas[0].Shapes[0].RadiusNM = 12 // the fire grew

	s.env.RegisterDelayedCallback(func() {
		s.env.SignalWorkflow(activities.SignalSync, snapshot(grown))
	}, 3*time.Hour)
	s.env.RegisterDelayedCallback(func() {
		s.env.SignalWorkflow(activities.SignalRemoved, activities.RemovedSignal{Reason: "gone"})
	}, 9*time.Hour)

	s.run(tfr, activities.LifecycleInput{})

	s.True(s.env.IsWorkflowCompleted())
	s.NoError(s.env.GetWorkflowError())

	posts := s.rec.all()
	s.Require().Len(posts, 3)
	s.Contains(posts[0].Text, "New TFR")
	s.Contains(posts[1].Text, "TFR updated")
	s.Contains(posts[1].Text, "grew", "the update should say what changed")
	s.Equal(posts[0].ID, posts[1].ReplyTo, "the update must reply to the root")
	s.Contains(posts[2].Text, "TFR cancelled")
}

// Repeated identical polls must announce once and never post an update. This is
// the duplicate-poll case, seen from inside the lifecycle workflow.
func (s *LifecycleSuite) TestDuplicatePollsPostOnce() {
	tfr := s.wildfire()
	s.env.SetStartTime(tfr.Start.Add(time.Hour))
	snap := snapshot(tfr)

	for i := 1; i <= 3; i++ {
		s.env.RegisterDelayedCallback(func() {
			s.env.SignalWorkflow(activities.SignalSync, snap)
		}, time.Duration(i)*time.Hour)
	}
	s.env.RegisterDelayedCallback(func() {
		s.env.SignalWorkflow(activities.SignalRemoved, activities.RemovedSignal{Reason: "gone"})
	}, 5*time.Hour)

	s.run(tfr, activities.LifecycleInput{Snapshot: snap})

	s.True(s.env.IsWorkflowCompleted())
	s.Equal(1, s.rec.countContaining("New TFR"),
		"three identical polls must announce the TFR only once")
	s.Zero(s.rec.countContaining("TFR updated"),
		"an unchanged sync must not post an update")
}

// An amendment that moves the TFR out of the region ends the workflow with a
// final note rather than leaving it tracking irrelevant airspace.
func (s *LifecycleSuite) TestModificationOutOfRegionCompletes() {
	tfr := s.wildfire()
	s.env.SetStartTime(tfr.Start.Add(time.Hour))
	s.regionOverlaps = false

	moved := s.wildfire()
	moved.Areas[0].Shapes[0].Center = [2]float64{-108.55, 39.06} // Grand Junction

	s.env.RegisterDelayedCallback(func() {
		s.env.SignalWorkflow(activities.SignalSync, snapshot(moved))
	}, 2*time.Hour)

	s.run(tfr, activities.LifecycleInput{})

	s.True(s.env.IsWorkflowCompleted())
	s.NoError(s.env.GetWorkflowError())
	s.Equal(1, s.rec.countContaining("no longer affects the Front Range"))
	s.Zero(s.rec.countContaining("TFR updated"),
		"a TFR leaving the region gets the out-of-area note, not an update")
}

// --- football: pre-scheduled, full happy path -----------------------------

// New immediately, nothing until the start, then ACTIVE, then ENDED at expiry.
func (s *LifecycleSuite) TestFootballTimingAndOrder() {
	tfr := s.football()
	startClock := tfr.Start.Add(-5 * 24 * time.Hour) // created 5 days before kickoff
	s.env.SetStartTime(startClock)

	// A minute before the effective time: only the announcement exists.
	s.env.RegisterDelayedCallback(func() {
		s.Equal(1, len(s.rec.all()),
			"nothing should be posted between the announcement and the start time")
		s.Equal(1, s.rec.countContaining("New TFR"))
	}, tfr.Start.Sub(startClock)-time.Minute)

	// A minute after: ACTIVE has been posted, ENDED has not.
	s.env.RegisterDelayedCallback(func() {
		s.Equal(1, s.rec.countContaining("TFR now ACTIVE"),
			"ACTIVE should be posted once the start time passes")
		s.Zero(s.rec.countContaining("TFR ended"), "it is too early for ENDED")
	}, tfr.Start.Sub(startClock)+time.Minute)

	s.run(tfr, activities.LifecycleInput{})

	s.True(s.env.IsWorkflowCompleted())
	s.NoError(s.env.GetWorkflowError())

	texts := s.rec.texts()
	s.Require().Len(texts, 3, "expected New, Active and Ended")
	s.Contains(texts[0], "New TFR")
	s.Contains(texts[1], "TFR now ACTIVE")
	s.Contains(texts[2], "TFR ended")
}

// Every follow-up must thread under the root message id.
func (s *LifecycleSuite) TestFootballThreading() {
	tfr := s.football()
	s.env.SetStartTime(tfr.Start.Add(-24 * time.Hour))

	s.run(tfr, activities.LifecycleInput{})
	s.True(s.env.IsWorkflowCompleted())

	posts := s.rec.all()
	s.Require().Len(posts, 3)

	root := posts[0]
	s.Zero(root.ReplyTo, "the root must not itself be a reply")
	for _, p := range posts[1:] {
		s.Equal(root.ID, p.ReplyTo, "follow-up %q must reply to the root", p.Text)
	}
}

// Idempotency keys must be scoped to the workflow and step, so that a
// ContinueAsNew or a retry cannot mint a new key for the same logical message.
func (s *LifecycleSuite) TestIdempotencyKeysAreStable() {
	tfr := s.football()
	s.env.SetStartTime(tfr.Start.Add(-time.Hour))

	s.run(tfr, activities.LifecycleInput{})
	s.True(s.env.IsWorkflowCompleted())

	seen := map[string]bool{}
	sawNewStep := false
	for _, p := range s.rec.all() {
		s.NotEmpty(p.Key, "every post must carry an idempotency key")
		s.False(seen[p.Key], "idempotency key %q was reused for two messages", p.Key)
		seen[p.Key] = true

		// Keys are "<workflow id>:<step>". The workflow id prefix is what scopes
		// them, so assert the shape rather than the test env's id constant.
		s.Contains(p.Key, ":", "key %q should be workflow-scoped", p.Key)
		if strings.HasSuffix(p.Key, ":"+string(telegram.StepNew)) {
			sawNewStep = true
		}
	}
	s.True(sawNewStep, "the announcement should use the %q step key", telegram.StepNew)
}

// A workflow resumed after a restart or a ContinueAsNew must not re-announce
// the TFR, and must keep threading under the original root.
func (s *LifecycleSuite) TestResumedWorkflowDoesNotRepostRoot() {
	tfr := s.football()
	s.env.SetStartTime(tfr.Start.Add(-time.Hour))

	const existingRoot = int64(4242)

	s.run(tfr, activities.LifecycleInput{
		RootMessageID: existingRoot,
		Announced:     true,
		// It was announced before kickoff, so the ACTIVE transition is still owed.
		AnnouncedWhilePending: true,
		PostedSteps:           map[string]int64{string(telegram.StepNew): existingRoot},
	})

	s.True(s.env.IsWorkflowCompleted())
	s.NoError(s.env.GetWorkflowError())

	s.Zero(s.rec.countContaining("New TFR"),
		"a resumed workflow must not re-announce the TFR")

	posts := s.rec.all()
	s.Require().NotEmpty(posts)
	for _, p := range posts {
		s.Equal(existingRoot, p.ReplyTo,
			"follow-ups must thread under the root carried across the restart")
	}
}

// A step already recorded as posted must never be posted again.
func (s *LifecycleSuite) TestPostedStepsAreNotRepeated() {
	tfr := s.football()
	s.env.SetStartTime(tfr.Start.Add(-time.Hour))

	// AnnouncedWhilePending is true so that the only thing suppressing the
	// ACTIVE message is the postedSteps record, which is what this test is about.
	s.run(tfr, activities.LifecycleInput{
		RootMessageID:         4242,
		Announced:             true,
		AnnouncedWhilePending: true,
		PostedSteps: map[string]int64{
			string(telegram.StepNew):    4242,
			string(telegram.StepActive): 4243,
		},
	})

	s.True(s.env.IsWorkflowCompleted())
	s.Zero(s.rec.countContaining("TFR now ACTIVE"),
		"an already-posted ACTIVE step must not be posted again")
	s.Equal(1, s.rec.countContaining("TFR ended"))
}

// The game is cancelled: the TFR drops off the list before kickoff, so the
// workflow posts "cancelled" and never posts "ACTIVE".
func (s *LifecycleSuite) TestFootballEarlyRemovalNeverGoesActive() {
	tfr := s.football()
	s.env.SetStartTime(tfr.Start.Add(-48 * time.Hour))

	s.env.RegisterDelayedCallback(func() {
		s.env.SignalWorkflow(activities.SignalRemoved, activities.RemovedSignal{
			Reason: "no longer present in the FAA TFR list",
		})
	}, 24*time.Hour) // still a day before kickoff

	s.run(tfr, activities.LifecycleInput{})

	s.True(s.env.IsWorkflowCompleted())
	s.NoError(s.env.GetWorkflowError())

	s.Zero(s.rec.countContaining("TFR now ACTIVE"),
		"a TFR removed before its start must never be announced as active")
	s.Equal(1, s.rec.countContaining("TFR cancelled"))
	s.Zero(s.rec.countContaining("TFR ended"))
}

// An amendment that pushes the start time back must not trigger ACTIVE early.
func (s *LifecycleSuite) TestPostponedStartDoesNotGoActiveEarly() {
	tfr := s.football()
	s.env.SetStartTime(tfr.Start.Add(-48 * time.Hour))

	postponed := s.football()
	newStart := tfr.Start.Add(24 * time.Hour)
	newEnd := tfr.End.Add(24 * time.Hour)
	postponed.Start = newStart
	postponed.End = &newEnd

	// Amend it a day before the original kickoff.
	s.env.RegisterDelayedCallback(func() {
		s.env.SignalWorkflow(activities.SignalSync, snapshot(postponed))
	}, 24*time.Hour)

	// At the ORIGINAL start time, ACTIVE must not have been posted.
	s.env.RegisterDelayedCallback(func() {
		s.Zero(s.rec.countContaining("TFR now ACTIVE"),
			"the postponed TFR must not go active at its original start time")
	}, 48*time.Hour+time.Minute)

	s.run(tfr, activities.LifecycleInput{})

	s.True(s.env.IsWorkflowCompleted())
	s.NoError(s.env.GetWorkflowError())
	s.Equal(1, s.rec.countContaining("TFR now ACTIVE"),
		"it should still go active, just a day later")
	s.Equal(1, s.rec.countContaining("TFR ended"))
}

// The query handler exposes enough state for an operator to see what happened.
func (s *LifecycleSuite) TestQueryState() {
	tfr := s.football()
	s.env.SetStartTime(tfr.Start.Add(-48 * time.Hour))

	s.env.RegisterDelayedCallback(func() {
		val, err := s.env.QueryWorkflow(activities.QueryState)
		s.Require().NoError(err)
		var st activities.LifecycleState
		s.Require().NoError(val.Get(&st))

		s.Equal(tfr.NotamID, st.NotamID)
		s.True(st.Announced)
		s.NotZero(st.RootMessageID)
		s.Contains(st.PostedSteps, string(telegram.StepNew))
		s.False(st.Active, "it has not started yet")
	}, time.Hour)

	s.run(tfr, activities.LifecycleInput{})
	s.True(s.env.IsWorkflowCompleted())
}
