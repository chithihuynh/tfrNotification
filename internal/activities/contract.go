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
type LifecycleInput struct {
	NotamID  string      `json:"notam_id"`
	Snapshot TFRSnapshot `json:"snapshot"`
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
