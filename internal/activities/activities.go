// Package activities holds every side effect the workflows need: HTTP to the
// FAA, HTTP to Telegram, and the Temporal client calls that start and signal
// lifecycle workflows. Nothing here is called from workflow code directly.
package activities

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"go.temporal.io/api/workflowservice/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"

	"github.com/chithihuynh/tfrNotification/internal/config"
	"github.com/chithihuynh/tfrNotification/internal/faa"
	"github.com/chithihuynh/tfrNotification/internal/filter"
	"github.com/chithihuynh/tfrNotification/internal/telegram"
)

// Activity names. Workflows refer to activities by these constants so a rename
// in Go cannot silently break a running workflow's history.
const (
	FetchAndFilterName  = "FetchAndFilterTFRs"
	EnsureLifecycleName = "EnsureLifecycleWorkflow"
	SignalRemovedName   = "SignalRemovedTFRs"
	PostMessageName     = "PostMessage"
	RefreshDetailName   = "RefreshDetail"
	PinDisclaimerName   = "PinDisclaimer"
	CheckRegionName     = "CheckRegionOverlap"
)

// CheckRegionInput asks whether an amended TFR still reaches the region.
type CheckRegionInput struct {
	TFR *faa.TFR `json:"tfr"`
}

// CheckRegionOutput reports the answer plus how close the TFR comes, for logs.
type CheckRegionOutput struct {
	Overlaps           bool    `json:"overlaps"`
	ClosestApproachNM  float64 `json:"closest_approach_nm"`
}

// CheckRegionOverlap re-tests an amended TFR's geometry against the region.
//
// The geometry test itself is pure, but the region polygon comes from a file
// read at worker start, so an operator can change the answer by editing
// REGION_GEOJSON_PATH and redeploying. Running it as an activity records the
// result in workflow history, which keeps replays of older runs deterministic.
func (a *Activities) CheckRegionOverlap(ctx context.Context, in CheckRegionInput) (*CheckRegionOutput, error) {
	if in.TFR == nil {
		return &CheckRegionOutput{Overlaps: false}, nil
	}
	out := &CheckRegionOutput{Overlaps: a.Filter.StillMatches(in.TFR)}
	if a.Filter.Region != nil {
		out.ClosestApproachNM = a.Filter.Region.ClosestApproachNM(in.TFR.AllShapes())
	}
	a.logger(ctx).Info("region re-check",
		"notam_id", in.TFR.NotamID,
		"overlaps", out.Overlaps,
		"closest_nm", out.ClosestApproachNM)
	return out, nil
}

// Activities carries the dependencies every activity method needs.
type Activities struct {
	FAA      *faa.Client
	Cache    *faa.DetailCache
	Filter   *filter.Filter
	Telegram telegram.Poster
	Temporal client.Client
	Cfg      *config.Config
	Log      *slog.Logger
}

// ---------------------------------------------------------------------------
// Polling
// ---------------------------------------------------------------------------

// TFRSnapshot is the workflow-visible view of a matched TFR. It is what travels
// in signals and workflow inputs, so it must stay JSON-serialisable.
type TFRSnapshot struct {
	TFR         *faa.TFR `json:"tfr"`
	Fingerprint string   `json:"fingerprint"`
}

// FetchAndFilterOutput is one poll's result.
type FetchAndFilterOutput struct {
	Matches []TFRSnapshot `json:"matches"`
	// SeenIDs is every NOTAM id in the list, used to detect removals.
	SeenIDs []string `json:"seen_ids"`
	// ListSize and CandidateCount are reported for observability.
	ListSize       int `json:"list_size"`
	CandidateCount int `json:"candidate_count"`
	// SoftErrors are per-NOTAM failures that did not abort the poll.
	SoftErrors []string `json:"soft_errors,omitempty"`
}

// FetchAndFilterTFRs fetches the FAA list, fetches details for candidates and
// returns the ones overlapping the configured region.
//
// A failure on an individual NOTAM is reported as a soft error rather than
// failing the activity: one malformed detail document must not stop every other
// TFR from being tracked.
func (a *Activities) FetchAndFilterTFRs(ctx context.Context) (*FetchAndFilterOutput, error) {
	log := a.logger(ctx)

	entries, err := a.FAA.FetchList(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch FAA list: %w", err)
	}

	res, err := a.Filter.Apply(ctx, entries)
	if err != nil {
		return nil, fmt.Errorf("filter TFRs: %w", err)
	}

	out := &FetchAndFilterOutput{
		SeenIDs:        res.SeenIDs,
		ListSize:       len(entries),
		CandidateCount: len(filter.Candidates(entries)),
	}
	for _, m := range res.Matches {
		out.Matches = append(out.Matches, TFRSnapshot{
			TFR:         m.TFR,
			Fingerprint: m.TFR.Fingerprint(),
		})
	}
	for _, e := range res.Errors {
		out.SoftErrors = append(out.SoftErrors, e.Error())
	}

	log.Info("poll complete",
		"list_size", out.ListSize,
		"candidates", out.CandidateCount,
		"matches", len(out.Matches),
		"soft_errors", len(out.SoftErrors),
		"cached_details", a.Cache.Len())

	return out, nil
}

// RefreshDetail re-fetches one TFR's detail document, bypassing the cache. The
// lifecycle workflow uses it after a modification signal to get authoritative
// geometry rather than trusting the payload it was handed.
func (a *Activities) RefreshDetail(ctx context.Context, notamID string) (*TFRSnapshot, error) {
	a.Cache.Forget(notamID)

	raw, err := a.FAA.FetchDetailXML(ctx, notamID)
	if err != nil {
		var he *faa.HTTPError
		if errors.As(err, &he) && he.IsNotFound() {
			// The NOTAM is gone. Retrying will not bring it back.
			return nil, temporal.NewNonRetryableApplicationError(
				fmt.Sprintf("detail for %s is gone (404)", notamID), "TFRNotFound", err)
		}
		return nil, err
	}

	tfr, err := faa.ParseDetail(raw, faa.ListEntry{NotamID: notamID})
	if err != nil {
		return nil, temporal.NewNonRetryableApplicationError(
			fmt.Sprintf("parse detail for %s", notamID), "TFRParseError", err)
	}
	return &TFRSnapshot{TFR: tfr, Fingerprint: tfr.Fingerprint()}, nil
}

// ---------------------------------------------------------------------------
// Lifecycle orchestration
// ---------------------------------------------------------------------------

// LifecycleWorkflowID is the deterministic id for a TFR's lifecycle workflow.
// It is the dedupe key: the same NOTAM always maps to the same id, so a second
// poll cannot start a second workflow for it.
func LifecycleWorkflowID(notamID string) string {
	return "tfr-" + faa.NormalizedID(notamID)
}

// EnsureLifecycleInput asks for a TFR to be tracked.
type EnsureLifecycleInput struct {
	Snapshot  TFRSnapshot `json:"snapshot"`
	TaskQueue string      `json:"task_queue"`
}

// EnsureLifecycleOutput reports what happened.
type EnsureLifecycleOutput struct {
	WorkflowID string `json:"workflow_id"`
	RunID      string `json:"run_id"`
	// Started is false when an existing run was signalled instead.
	Started bool `json:"started"`
}

// EnsureLifecycleWorkflow starts a TFRLifecycleWorkflow for a TFR, or signals
// the running one if it already exists.
//
// This uses SignalWithStartWorkflow, which gives dedupe and modification
// delivery from a single call: Temporal starts the workflow if no run with that
// id is open and delivers the signal either way. There is no window in which two
// polls could both decide to start the same workflow. The lifecycle workflow
// treats a sync signal whose fingerprint matches its own as a no-op, so the
// signal that necessarily accompanies a fresh start costs nothing.
func (a *Activities) EnsureLifecycleWorkflow(ctx context.Context, in EnsureLifecycleInput) (*EnsureLifecycleOutput, error) {
	log := a.logger(ctx)
	wfID := LifecycleWorkflowID(in.Snapshot.TFR.NotamID)

	taskQueue := in.TaskQueue
	if taskQueue == "" {
		taskQueue = a.Cfg.TemporalTaskQueue
	}

	opts := client.StartWorkflowOptions{
		ID:        wfID,
		TaskQueue: taskQueue,
		// A TFR can outlive any fixed timeout (wildfires run for weeks), so the
		// execution is deliberately unbounded and ends only on its own terms.
		WorkflowExecutionTimeout: 0,
	}

	run, err := a.Temporal.SignalWithStartWorkflow(
		ctx,
		wfID,
		SignalSync,
		in.Snapshot,
		opts,
		LifecycleWorkflowType,
		LifecycleInput{
			NotamID:  in.Snapshot.TFR.NotamID,
			Snapshot: in.Snapshot,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("signal-with-start %s: %w", wfID, err)
	}

	out := &EnsureLifecycleOutput{WorkflowID: wfID, RunID: run.GetRunID()}
	log.Debug("ensured lifecycle workflow", "workflow_id", wfID, "run_id", out.RunID)
	return out, nil
}

// SignalRemovedInput lists the NOTAM ids still present in the FAA list.
type SignalRemovedInput struct {
	SeenIDs []string `json:"seen_ids"`
}

// SignalRemovedOutput reports which workflows were told their TFR is gone.
type SignalRemovedOutput struct {
	RemovedIDs []string `json:"removed_ids"`
	// Skipped counts running workflows we could not signal; they are retried
	// next poll rather than failing this one.
	Skipped int `json:"skipped"`
}

// SignalRemovedTFRs signals every running lifecycle workflow whose NOTAM has
// dropped out of the FAA list.
//
// Running workflows are discovered through visibility rather than kept in poller
// state, because the poller runs from a Schedule and so has no memory between
// runs. A visibility query is eventually consistent; a TFR that briefly fails to
// appear is simply signalled on the next poll.
func (a *Activities) SignalRemovedTFRs(ctx context.Context, in SignalRemovedInput) (*SignalRemovedOutput, error) {
	log := a.logger(ctx)

	seen := make(map[string]bool, len(in.SeenIDs))
	for _, id := range in.SeenIDs {
		seen[LifecycleWorkflowID(id)] = true
	}

	running, err := a.listRunningLifecycles(ctx)
	if err != nil {
		return nil, fmt.Errorf("list running lifecycle workflows: %w", err)
	}

	out := &SignalRemovedOutput{}
	for _, wfID := range running {
		if seen[wfID] {
			continue
		}
		if err := a.Temporal.SignalWorkflow(ctx, wfID, "", SignalRemoved, RemovedSignal{
			Reason: "no longer present in the FAA TFR list",
		}); err != nil {
			// The workflow may have completed between the query and the signal.
			// That is the expected race, not an error worth failing the poll for.
			log.Debug("could not signal removal", "workflow_id", wfID, "err", err)
			out.Skipped++
			continue
		}
		out.RemovedIDs = append(out.RemovedIDs, wfID)
	}

	if len(out.RemovedIDs) > 0 {
		log.Info("signalled removed TFRs", "count", len(out.RemovedIDs), "ids", out.RemovedIDs)
	}
	return out, nil
}

func (a *Activities) listRunningLifecycles(ctx context.Context) ([]string, error) {
	query := fmt.Sprintf(`WorkflowType = %q AND ExecutionStatus = "Running"`, LifecycleWorkflowType)

	var (
		ids       []string
		nextToken []byte
	)
	for {
		resp, err := a.Temporal.ListWorkflow(ctx, &workflowservice.ListWorkflowExecutionsRequest{
			Namespace:     a.Cfg.TemporalNamespace,
			Query:         query,
			NextPageToken: nextToken,
		})
		if err != nil {
			return nil, err
		}
		for _, e := range resp.GetExecutions() {
			if id := e.GetExecution().GetWorkflowId(); strings.HasPrefix(id, "tfr-") {
				ids = append(ids, id)
			}
		}
		nextToken = resp.GetNextPageToken()
		if len(nextToken) == 0 {
			break
		}
	}
	return ids, nil
}

// ---------------------------------------------------------------------------
// Telegram
// ---------------------------------------------------------------------------

// PostMessageInput is one notification to publish.
type PostMessageInput struct {
	Text    string `json:"text"`
	ReplyTo int64  `json:"reply_to"`
	// IdempotencyKey is "<workflowID>:<step>".
	IdempotencyKey string `json:"idempotency_key"`
	DisablePreview bool   `json:"disable_preview"`
}

// PostMessageOutput carries the id the workflow must remember.
type PostMessageOutput struct {
	MessageID int64 `json:"message_id"`
}

// PostMessage publishes one notification to the channel.
//
// Telegram 429s are handled inside the client, which honours retry_after. Errors
// that could never succeed on retry (bad token, missing post permission) are
// returned as non-retryable so Temporal stops immediately instead of backing off
// against a wall.
func (a *Activities) PostMessage(ctx context.Context, in PostMessageInput) (*PostMessageOutput, error) {
	id, err := a.Telegram.Send(ctx, telegram.SendRequest{
		Text:           in.Text,
		ReplyTo:        in.ReplyTo,
		IdempotencyKey: in.IdempotencyKey,
		DisablePreview: in.DisablePreview,
	})
	if err != nil {
		var apiErr *telegram.APIError
		if errors.As(err, &apiErr) && apiErr.IsPermanent() {
			return nil, temporal.NewNonRetryableApplicationError(
				apiErr.Error(), "TelegramPermanentError", err)
		}
		return nil, err
	}
	return &PostMessageOutput{MessageID: id}, nil
}

// PinDisclaimer posts and pins the standing disclaimer if the channel has no
// pinned message yet. It is safe to call on every worker start.
func (a *Activities) PinDisclaimer(ctx context.Context) (*PostMessageOutput, error) {
	id, pinned, err := a.Telegram.PinDisclaimerIfAbsent(ctx)
	if err != nil {
		return nil, err
	}
	a.logger(ctx).Info("disclaimer checked", "message_id", id, "newly_pinned", pinned)
	return &PostMessageOutput{MessageID: id}, nil
}

func (a *Activities) logger(ctx context.Context) *slog.Logger {
	log := a.Log
	if log == nil {
		log = slog.Default()
	}
	if activity.IsActivity(ctx) {
		info := activity.GetInfo(ctx)
		return log.With("activity", info.ActivityType.Name, "workflow_id", info.WorkflowExecution.ID)
	}
	return log
}

// DefaultRetryPolicy is the retry policy for ordinary network activities.
func DefaultRetryPolicy() *temporal.RetryPolicy {
	return &temporal.RetryPolicy{
		InitialInterval:    2 * time.Second,
		BackoffCoefficient: 2.0,
		MaximumInterval:    2 * time.Minute,
		// Unbounded attempts: a TFR workflow may live for weeks and an outage
		// should delay notifications, not abandon the TFR.
		MaximumAttempts: 0,
		NonRetryableErrorTypes: []string{
			"TelegramPermanentError",
			"TFRParseError",
		},
	}
}
