package activities

import (
	"context"
	"fmt"

	"github.com/chithihuynh/tfrNotification/internal/faa"
	"github.com/chithihuynh/tfrNotification/internal/filter"
	"github.com/chithihuynh/tfrNotification/internal/telegram"
)

// Activites carries the dependencies every activity method needs. Making
// activites methods on a struct rather than free functions is how you inject
// clients without package-level globals
type Activities struct {
	Telegram telegram.Poster
	FAA      *faa.Client
	Filter   *filter.Filter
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

func (a *Activities) PostMessage(ctx context.Context, in PostMessageInput) (*PostMessageOutput, error) {
	id, err := a.Telegram.Send(ctx, telegram.SendRequest{
		Text:    in.Text,
		ReplyTo: in.ReplyTo,
	})
	if err != nil {
		return nil, err
	}
	fmt.Printf("%+v\n", a)
	return &PostMessageOutput{MessageID: id}, nil
}

// Second activity
type TFRSnapshot struct {
	TFR         *faa.TFR `json:"tfr"`
	FingerPrint string   `json:"fingerprint"`
}

type FetchAndFilterOutput struct {
	Matches  []TFRSnapshot `json:"matches"`
	SeedIDs  []string      `json:"seen_ids"`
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
		SeedIDs:  res.SeenIDs,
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
