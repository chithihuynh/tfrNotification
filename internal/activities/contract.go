package activities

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
)

// Signal names, also wire format.
const (
	SignalSync    = "tfr-sync"
	SignalRemoved = "tfr-removed"
)
