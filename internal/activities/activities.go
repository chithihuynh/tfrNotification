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

	fmt.Printf("matches=%d  seen=%d  soft errors=%d\n",
		len(res.Matches), len(res.SeenIDs), len(res.Errors))

	fmt.Printf("\nres.Matches i\n")
	for _, m := range res.Matches {
		fmt.Printf("  MATCH %s — %s\n", m.Entry.NotamID, m.Reason)
		fmt.Printf("    %s | start=%s | hasEnd=%v | shapes=%d\n",
			m.Entry.Description, m.TFR.Start, m.TFR.HasEnd(), len(m.TFR.AllShapes()))
	}
	fmt.Printf("\nres.Matches f\n")

	for _, e := range res.Errors {
		fmt.Printf("  soft error: %v\n", e)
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
