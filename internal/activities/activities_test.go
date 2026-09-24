package activities

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/chithihuynh/tfrNotification/internal/config"
	"github.com/chithihuynh/tfrNotification/internal/faa"
	"github.com/chithihuynh/tfrNotification/internal/filter"
	"github.com/chithihuynh/tfrNotification/internal/geo"
	"github.com/chithihuynh/tfrNotification/internal/telegram"
)

// An activity is an ordinary Go function. Nothing about it requires Temporal to
// be running, or even imported — so you can call it directly and watch what it
// does. This is the fastest feedback loop you have until Part 3.
//
//	go test -v ./internal/activities/
func TestFetchAndFilterTFRs(t *testing.T) {
	region, err := geo.LoadRegion("../../configs/front_range.geojson", 100)
	if err != nil {
		t.Fatal(err)
	}

	client := faa.NewClient()
	cache := faa.NewDetailCache(client, faa.DefaultCacheTTL)
	f, err := filter.New(config.FilterFrontRange, region, cache)
	if err != nil {
		t.Fatal(err)
	}

	a := &Activities{FAA: client, Filter: f}

	out, err := a.FetchAndFilterTFRs(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	t.Logf("list=%d matches=%d seen=%d", out.ListSize, len(out.Matches), len(out.SeedIDs))
	for _, m := range out.Matches {
		t.Logf("%s	fingerprint=%s", m.TFR.NotamID, m.FingerPrint)
	}

	t.Logf("cache: %+v", cache)
	t.Logf("cached details: %d", cache.Len())

}

func TestPostMessage(t *testing.T) {
	// DryRunClient satisfies telegram.Poster but never touches the network.
	// It records what it was asked to send and hands back fake message ids.
	dry := telegram.NewDryRunClient(nil)

	a := &Activities{Telegram: dry}

	out, err := a.PostMessage(context.Background(), PostMessageInput{
		Text: "🔥 New TFR — Front Range\nNOTAM: 6/5678",
	})
	if err != nil {
		t.Fatalf("PostMessage: %v", err)
	}

	t.Logf("activity returned message id: %d", out.MessageID)

	sent := dry.Messages()
	if len(sent) != 1 {
		t.Fatalf("recorded %d messages, want 1", len(sent))
	}
	t.Logf("text that would have been posted:\n%s", sent[0].Text)

	if out.MessageID == 0 {
		t.Error("message id should be non-zero so replies can thread to it")
	}
}

// Threading is the reason PostMessageOutput carries a message id at all: the
// first message becomes the thread root, and later ones reply to it.
func TestPostMessageThreading(t *testing.T) {
	dry := telegram.NewDryRunClient(nil)
	a := &Activities{Telegram: dry}
	ctx := context.Background()

	root, err := a.PostMessage(ctx, PostMessageInput{Text: "New TFR"})
	if err != nil {
		t.Fatal(err)
	}

	_, err = a.PostMessage(ctx, PostMessageInput{
		Text:    "TFR now ACTIVE",
		ReplyTo: root.MessageID,
	})
	if err != nil {
		t.Fatal(err)
	}

	sent := dry.Messages()
	if len(sent) != 2 {
		t.Fatalf("recorded %d messages, want 2", len(sent))
	}
	if sent[1].ReplyTo != root.MessageID {
		t.Errorf("follow-up replied to %d, want the root %d",
			sent[1].ReplyTo, root.MessageID)
	}
	t.Logf("root id %d, follow-up replied to %d", root.MessageID, sent[1].ReplyTo)
}

// Temporal serialises activity inputs to JSON and stores them in workflow
// history, so the struct tags decide your wire format. Printing it is the
// quickest way to catch a mistyped tag, which the compiler will never flag.
func TestPostMessageInputSerialisation(t *testing.T) {
	b, err := json.Marshal(PostMessageInput{Text: "hello", ReplyTo: 42})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("what Temporal would store: %s", b)

	var decoded map[string]any
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"text", "reply_to"} {
		if _, ok := decoded[want]; !ok {
			t.Errorf("expected a %q key; got %v", want, keys(decoded))
		}
	}
}

func keys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
