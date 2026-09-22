package activities

// This file holds the contract shared between the poller, the lifecycle
// workflow and the activities that signal them: workflow type names, signal
// names and signal payloads.
//
// It lives in the activities package rather than in workflows because the
// dependency has to point one way. Workflow code imports this package for
// activity names and argument types; activity code needs the workflow type name
// and signal names to start and signal lifecycle workflows. Putting the contract
// here lets workflows import activities and keeps activities free of any import
// of workflows, which would otherwise be a cycle.

// Workflow type names. These are recorded in workflow histories, so changing one
// orphans every running execution of the old name. Treat them as wire format.
const (
	// PollerWorkflowType runs on a Temporal Schedule.
	PollerWorkflowType = "PollerWorkflow"
	// LifecycleWorkflowType runs once per tracked TFR.
	LifecycleWorkflowType = "TFRLifecycleWorkflow"
)

// Signal names accepted by TFRLifecycleWorkflow.
const (
	// SignalSync delivers the latest known state of a TFR. It is sent on every
	// poll via SignalWithStart, including the poll that starts the workflow. The
	// workflow compares fingerprints and treats a matching one as a no-op, so
	// "modified" is just "a sync whose fingerprint differs".
	SignalSync = "tfr-sync"

	// SignalRemoved reports that the NOTAM has left the FAA list, which means it
	// was cancelled or has already ended.
	SignalRemoved = "tfr-removed"
)

// Query names exposed by TFRLifecycleWorkflow for operators and tests.
const (
	// QueryState returns the workflow's current LifecycleState.
	QueryState = "tfr-state"
)

// LifecycleInput starts a TFRLifecycleWorkflow.
type LifecycleInput struct {
	NotamID  string      `json:"notam_id"`
	Snapshot TFRSnapshot `json:"snapshot"`

	// RootMessageID carries the thread root across a ContinueAsNew. It is zero
	// on a genuinely new workflow, which is how the workflow knows it still has
	// to post the "New TFR" message.
	RootMessageID int64 `json:"root_message_id,omitempty"`

	// PostedSteps carries which lifecycle steps have already been published,
	// mapped to the message id each produced. It survives ContinueAsNew so a
	// long-lived TFR cannot re-announce itself after a history reset.
	PostedSteps map[string]int64 `json:"posted_steps,omitempty"`

	// Announced marks that the "New TFR" message was posted in an earlier run.
	Announced bool `json:"announced,omitempty"`

	// AnnouncedWhilePending records whether the TFR was still in the future at
	// the moment it was announced. Only then is there a transition to report:
	// a TFR already in effect when first seen has already been described as
	// "In effect now", so a later "now ACTIVE" would say the same thing twice.
	AnnouncedWhilePending bool `json:"announced_while_pending,omitempty"`

	// SyncCount is the number of sync signals handled in the CURRENT run. It is
	// reset on ContinueAsNew because its only job is to decide when to restart.
	SyncCount int `json:"sync_count,omitempty"`

	// UpdateCount is the number of amendment messages published across ALL runs.
	// Unlike SyncCount it must never reset: it numbers the per-amendment
	// idempotency keys, and a reset would make run N+1 reuse a key from run N,
	// causing a genuine update to be suppressed as an already-posted step.
	UpdateCount int `json:"update_count,omitempty"`
}

// RemovedSignal is the payload of SignalRemoved.
type RemovedSignal struct {
	Reason string `json:"reason"`
}

// LifecycleState is what QueryState returns.
type LifecycleState struct {
	NotamID       string           `json:"notam_id"`
	Fingerprint   string           `json:"fingerprint"`
	RootMessageID int64            `json:"root_message_id"`
	Announced     bool             `json:"announced"`
	Active        bool             `json:"active"`
	PostedSteps   map[string]int64 `json:"posted_steps"`
	SyncCount     int              `json:"sync_count"`
}

// PollerInput configures one run of the PollerWorkflow.
type PollerInput struct {
	// TaskQueue is the queue lifecycle workflows are started on. Empty means
	// the worker's configured queue.
	TaskQueue string `json:"task_queue,omitempty"`
}

// PollerOutput summarises one poll, which shows up in the Schedule's run history.
type PollerOutput struct {
	ListSize       int      `json:"list_size"`
	CandidateCount int      `json:"candidate_count"`
	MatchCount     int      `json:"match_count"`
	StartedOrSynced int     `json:"started_or_synced"`
	RemovedSignalled int    `json:"removed_signalled"`
	SoftErrors     []string `json:"soft_errors,omitempty"`
}
