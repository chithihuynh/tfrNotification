package activities

import (
	"context"
	"encoding/json"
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
	fmt.Printf("out: listSize=%d  matches=%d  seen=%d\n",
		out.ListSize, len(out.Matches), len(out.SeedIDs))

	for i, m := range out.Matches {
		fmt.Printf("  [%d] %s  fingerprint=%s  start=%s  shapes=%d\n",
			i, m.TFR.NotamID, m.FingerPrint, m.TFR.Start, len(m.TFR.AllShapes()))
	}

	if len(out.Matches) > 0 {
		b, _ := json.MarshalIndent(out.Matches[0], "", "  ")
		fmt.Printf("first match:\n%s\n", b)
	}

	return out, nil
}
