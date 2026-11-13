package activities

import (
	"context"
	"fmt"

	"github.com/chithihuynh/tfrNotification/internal/faa"
	"github.com/chithihuynh/tfrNotification/internal/filter"
	"github.com/chithihuynh/tfrNotification/internal/telegram"
	"go.temporal.io/sdk/client"
)

// Activites carries the dependencies every activity method needs. Making
// activites methods on a struct rather than free functions is how you inject
// clients without package-level globals
type Activities struct {
	Telegram telegram.Poster
	FAA      *faa.Client
	Filter   *filter.Filter

	// Temporal is used by the poller's activities to start and signal
	// lifecycle workflows. An activity is ordinary Go code, so it may call the
	// server directly — workflow code may not.
	Temporal client.Client

	// TaskQueue is where started lifecycle workflows are scheduled, and
	// Namespace scopes the workflow list query. Narrow fields rather than the
	// whole config, so a test can construct Activities with just these.
	TaskQueue string
	Namespace string
}

type PostMessageInput struct {
	Text    string `json:"text"`
	ReplyTo int64  `json:"reply_to"`

	// IdempotencyKey identifies this message globally. The Telegram client
	// keeps an in-process map from key to message id, so a retry that lands on
	// the same worker returns the original id instead of sending again.
	//
	// It must be stable across retries of the same logical message and
	// distinct for every different message, including messages from other
	// TFRs' workflows — the client is shared by all of them.
	IdempotencyKey string `json:"idempotency_key"`
}

type PostMessageOutput struct {
	MessageID int64 `json:"message_id"`
}

// PostMessage sends one message to the Telegram channel and returns its id.
//
// The idempotency key is passed straight through to the client, which keeps an
// in-process map from key to message id. That absorbs a Temporal retry landing
// on this same worker; a retry on a different worker, or after a restart, has
// no such memory and will send again.
func (a *Activities) PostMessage(ctx context.Context, in PostMessageInput) (*PostMessageOutput, error) {
	id, err := a.Telegram.Send(ctx, telegram.SendRequest{
		Text:           in.Text,
		ReplyTo:        in.ReplyTo,
		IdempotencyKey: in.IdempotencyKey,
	})
	if err != nil {
		return nil, err
	}

	return &PostMessageOutput{MessageID: id}, nil
}

// Second activity
type TFRSnapshot struct {
	TFR         *faa.TFR `json:"tfr"`
	FingerPrint string   `json:"fingerprint"`
}

type FetchAndFilterOutput struct {
	Matches  []TFRSnapshot `json:"matches"`
	SeenIDs  []string      `json:"seen_ids"`
	ListSize int           `json:"list_size"`
}

func (a *Activities) FetchAndFilterTFRs(ctx context.Context) (*FetchAndFilterOutput, error) {
	// Fetch
	entries, err := a.FAA.FetchList(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetch FAA list: %w", err)
	}

	// Filter
	res, err := a.Filter.Apply(ctx, entries)
	if err != nil {
		return nil, fmt.Errorf("filter TFRs: %w", err)
	}

	// Convert
	out := &FetchAndFilterOutput{
		SeenIDs:  res.SeenIDs,
		ListSize: len(entries),
	}

	for _, m := range res.Matches {
		out.Matches = append(out.Matches, TFRSnapshot{
			TFR:         m.TFR,
			FingerPrint: m.TFR.Fingerprint(),
		})
	}

	return out, nil
}

// --- CheckRegion ----------------------------------------------------------

// CheckRegionInput is one geometry question: does this TFR still reach the
// configured region?
//
// The TFR travels as JSON rather than just its NOTAM id, because the whole
// point is to test the AMENDED shapes the workflow is holding — not to look
// the TFR up again and risk testing a third, newer version.
type CheckRegionInput struct {
	TFR *faa.TFR `json:"tfr"`
}

// CheckRegionOutput is the answer, recorded in workflow history.
type CheckRegionOutput struct {
	// InRegion is the decision the workflow branches on.
	InRegion bool `json:"in_region"`

	// Reason is for logs and for reading a past execution with
	// `temporal workflow show`. Nothing branches on it.
	Reason string `json:"reason"`
}

// CheckRegion tests whether a TFR's geometry still overlaps the configured
// region.
//
// This is a pure computation with no I/O, which is exactly why it is tempting
// to call inline from workflow code. It must not be. The polygon is read from
// a GeoJSON file at worker start, so it is worker-local mutable state: a
// redeploy with a different file or buffer would make the same TFR answer
// differently, and a replaying workflow would take a branch its history says
// it did not take.
//
// Running it here makes the ANSWER durable. It is written to history once, and
// every later replay reads the recorded value instead of recomputing it.
func (a *Activities) CheckRegion(ctx context.Context, in CheckRegionInput) (*CheckRegionOutput, error) {
	// A nil TFR is a programming error upstream, not a geometry result. Saying
	// "out of region" here would quietly stop tracking a live restriction.
	if in.TFR == nil {
		return nil, fmt.Errorf("check region: nil TFR")
	}

	// state mode filters on the NOTAM's filed state and has no polygon at all
	// (filter.New permits a nil Region outside front_range mode). Re-checking
	// geometry would be answering a question this deployment never asked, so
	// keep tracking.
	if a.Filter == nil || a.Filter.Region == nil {
		return &CheckRegionOutput{
			InRegion: true,
			Reason:   "no region configured; geometry not checked",
		}, nil
	}

	region := a.Filter.Region

	if region.OverlapsTFR(in.TFR) {
		return &CheckRegionOutput{
			InRegion: true,
			Reason:   "still overlaps " + region.Name(),
		}, nil
	}

	return &CheckRegionOutput{
		InRegion: false,
		Reason:   "amended area no longer reaches " + region.Name(),
	}, nil
}
