package activities

import "github.com/chithihuynh/tfrNotification/internal/faa"

// Names written into workflow history. These are wire format: changing one
// orphans every running execution that referenced the old value, so they are
// kept apart from the Go identifiers that happen to implement them.
//
// They live here rather than in the workflows package because an activity
// needs them too, and workflows already imports activities — reversing that
// would be an import cycle.
const (
	LifecycleWorkflowType = "TFRLifecycleWorkflow"
	PollerWorkflowType    = "TFRPollerWorkflow"

	PostMessageName       = "PostMessage"
	FetchAndFilterName    = "FetchAndFilterTFRs"
	EnsureLifecycleName   = "EnsureLifecycle"
	ReconcileRemovalsName = "ReconcileRemovals"
	CheckRegionName       = "CheckRegion"
)

// Signal names, also wire format.
const (
	SignalSync    = "tfr-sync"
	SignalRemoved = "tfr-removed"
)

// Schedule and poll identities.
//
// The schedule id is not written into workflow history, but it is the handle
// every operator command uses — `temporal schedule describe --schedule-id
// tfr-poller-schedule` — so it is just as much a name you cannot change
// casually. PollerWorkflowID is wire format in the usual sense: it lands in
// WorkflowExecutionStarted.
const (
	PollerScheduleID = "tfr-poller-schedule"
	PollerWorkflowID = "tfr-poll"
)

// LifecycleInput is what a lifecycle workflow is started with. It crosses the
// boundary as JSON, so it lives here beside the names.
//
// It has two callers:
//
//   - The poller starts a FIRST run through SignalWithStart, and leaves
//     Continued nil.
//   - The workflow starts a CONTINUED run of itself through ContinueAsNew, and
//     fills Continued in.
//
// Whether Continued is nil is how a run tells which kind it is.
type LifecycleInput struct {
	NotamID string `json:"notam_id"`

	// Snapshot is the TFR as this run should start out believing it to be.
	//
	// On a first run that is the poller's view. On a continued run it is the
	// previous run's CURRENT snapshot, with every amendment applied, not the one
	// that run was started with. Carrying the original would quietly roll the
	// TFR back to how it looked when it was first announced.
	Snapshot TFRSnapshot `json:"snapshot"`

	// Continued is the TFR's story so far. Present only when this run was
	// started by ContinueAsNew; nil on a first run.
	Continued *ContinuedState `json:"continued,omitempty"`
}

// ContinuedState is everything about the TFR's life that a new run cannot work
// out for itself: page one of a fresh history.
//
// The test for adding a field here: is it about the TFR, or about this run's
// history? About the TFR, carry it. About the history, leave it out so it
// resets. syncCount is deliberately absent: it measures one run's history, so
// the new run must start it at zero.
type ContinuedState struct {
	// RootMessageID is the announcement's Telegram message id. Every follow-up
	// replies to it; without it the thread breaks.
	RootMessageID int64 `json:"root_message_id"`

	// PostedSteps maps each post key already sent to the message id it
	// produced. It is the duplicate check's memory.
	PostedSteps map[string]int64 `json:"posted_steps"`

	// Amendments numbers the StepUpdated post keys, and must travel WITH
	// PostedSteps. Carry the map but reset this, and the next amendment is
	// named "updated:1" again, found already posted, and silently dropped.
	Amendments int `json:"amendments"`
}

// RemovalInfo is the payload. Like an activity input it is serialised to JSON,
// so it needs tags
type RemovalInfo struct {
	Reason string `json:"reason"`
}

// LifecycleWorkflowID is the workflow id for one TFR. Also wire format: it is
// recorded in WorkflowExecutionStarted, read back by GetInfo, and used to
// scope idempotency keys — so it must be the same string forever.
//
//	6/5408 -> tfr-6_5408
func LifecycleWorkflowID(notamID string) string {
	return "tfr-" + faa.NormalizedID(notamID)
}
