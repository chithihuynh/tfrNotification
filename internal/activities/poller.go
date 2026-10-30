package activities

import (
	"context"
	"fmt"

	"go.temporal.io/sdk/client"
)

type EnsureLifecycleInput struct {
	Snapshot TFRSnapshot `json:"snapshot"`
}

type EnsureLifecycleOutput struct {
	WorkflowID string `json:"workflow_id"`
	RunID      string `json:"run_id"`
}

// EnsureLifecycle guarantees that one TFR has a lifecycle workflow holding the
// current snapshot. It does not ask whether that workflow exists: the server
// decides, atomically, under the same lock that enforces workflow id
// uniqueness.
//
// Starting it if absent and signalling it if present are one operation, so
// there is no window between the two for a second poll to land in.
func (a *Activities) EnsureLifecycle(ctx context.Context, in EnsureLifecycleInput) (*EnsureLifecycleOutput, error) {
	if in.Snapshot.TFR == nil {
		return nil, fmt.
			Errorf("ensure lifecycle: snapshot carries no TFR")
	}

	notamID := in.Snapshot.TFR.NotamID
	wfID := LifecycleWorkflowID(notamID)

	// No ID here — the dedicated parameter below carries it. The default
	// WorkflowIDReusePolicy allows a new run once a previous one has closed,
	// which is what we want: a reissued NOTAM gets a fresh workflow under the
	// same id, rather than being blocked forever.
	opts := client.StartWorkflowOptions{
		TaskQueue: a.TaskQueue,
	}

	run, err := a.Temporal.SignalWithStartWorkflow(
		ctx,
		wfID,
		SignalSync, in.Snapshot, // the signal, delivered either way
		opts,
		LifecycleWorkflowType, // the workflow, only if it needs starting
		LifecycleInput{
			NotamID:  notamID,
			Snapshot: in.Snapshot,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("signal with start %s: %w", wfID, err)
	}

	return &EnsureLifecycleOutput{
		WorkflowID: run.GetID(),
		RunID:      run.GetRunID(),
	}, nil
}
