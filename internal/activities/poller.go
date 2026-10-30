package activities

import (
	"context"
	"fmt"

	"go.temporal.io/api/workflowservice/v1"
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

type ReconcileRemovalsInput struct {
	SeenIDs  []string `json:"seen_ids"`
	ListSize int      `json:"list_size"`
}

type ReconcileRemovalsOutput struct {
	Running    int      `json:"running"`
	Signalled  []string `json:"signalled"`
	Skipped    string   `json:"skipped,omitempty"`
	SoftErrors []string `json:"soft_errors,omitempty"`
}

// ReconcileRemovals signals every tracked TFR that has vanished from the FAA
// feed. The set of running lifecycle workflows IS the record of what is being
// tracked — there is no separate store to keep in sync.
func (a *Activities) ReconcileRemovals(ctx context.Context, in ReconcileRemovalsInput) (*ReconcileRemovalsOutput, error) {
	out := &ReconcileRemovalsOutput{}

	// Every TFR this poll saw, expressed as the workflow id it would have.
	// Built forwards with the same function the poller starts them with, so
	// nothing has to un-normalise an id.
	expected := make(map[string]bool, len(in.SeenIDs))
	for _, notamID := range in.SeenIDs {
		expected[LifecycleWorkflowID(notamID)] = true
	}

	running, err := a.runningLifecycleIDs(ctx)
	if err != nil {
		return nil, err
	}
	out.Running = len(running)

	// A truncated feed makes every tracked TFR look removed at once. Running
	// workflows are a subset of matches, which are a subset of the list — so a
	// list smaller than what we are tracking cannot be the truth.
	switch {
	case in.ListSize == 0:
		out.Skipped = "the FAA list was empty"
	case in.ListSize < len(running):
		out.Skipped = fmt.Sprintf("the FAA list had %d entries but %d TFRs are tracked",
			in.ListSize, len(running))
	}
	if out.Skipped != "" {
		return out, nil
	}

	for _, wfID := range running {
		if expected[wfID] {
			continue
		}

		err := a.Temporal.SignalWorkflow(ctx, wfID, "",
			SignalRemoved, RemovalInfo{Reason: "no longer in the FAA list"})
		if err != nil {
			// A workflow that closed between the list and this call is gone
			// from under us. Soft: one stale list entry must not fail the poll.
			out.SoftErrors = append(out.SoftErrors,
				fmt.Sprintf("%s: %v", wfID, err))
			continue
		}
		out.Signalled = append(out.Signalled, wfID)
	}
	return out, nil
}

// runningLifecycleIDs returns the workflow id of every open lifecycle
// execution. Visibility is eventually consistent, so a workflow started
// moments ago may be absent — which is the safe direction: it simply is not
// reconciled this round.
func (a *Activities) runningLifecycleIDs(ctx context.Context) ([]string, error) {
	query := fmt.Sprintf(
		`WorkflowType = %q AND ExecutionStatus = "Running"`, LifecycleWorkflowType)

	var ids []string
	var token []byte

	for {
		resp, err := a.Temporal.ListWorkflow(ctx,
			&workflowservice.ListWorkflowExecutionsRequest{
				Namespace:     a.Namespace,
				Query:         query,
				PageSize:      100,
				NextPageToken: token,
			})
		if err != nil {
			return nil, fmt.Errorf("list lifecycle workflows: %w", err)
		}

		for _, e := range resp.Executions {
			ids = append(ids, e.Execution.WorkflowId)
		}

		token = resp.NextPageToken
		if len(token) == 0 {
			return ids, nil
		}
	}
}
