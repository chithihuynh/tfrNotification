// Command tfrcheck runs one poll of the FAA feed and prints what it finds.
//
// This is the starting point for TUTORIAL.md. It exercises every piece of the
// domain layer — the FAA client, the XML parser, the geometry filter, the
// message formatter — and deliberately contains no Temporal at all.
//
// Run it and you will see the messages the service would send, right now:
//
//	go run ./cmd/tfrcheck
//	go run ./cmd/tfrcheck -mode state
//
// What it cannot do is the entire point of the tutorial:
//
//   - it forgets everything the moment it exits, so it cannot tell a TFR it has
//     already announced from a new one
//   - it cannot wait. A TFR starting in six hours needs a message in six hours,
//     and a process that exits in two seconds has no way to deliver it
//   - if it crashes halfway through, it has no idea what it already did
//
// Those three gaps are what Temporal fills. TUTORIAL.md rebuilds that layer.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	// Embed the timezone database so America/Denver resolves anywhere.
	_ "time/tzdata"

	"github.com/chithihuynh/tfrNotification/internal/config"
	"github.com/chithihuynh/tfrNotification/internal/faa"
	"github.com/chithihuynh/tfrNotification/internal/filter"
	"github.com/chithihuynh/tfrNotification/internal/geo"
	"github.com/chithihuynh/tfrNotification/internal/telegram"
)

func main() {
	var (
		mode    = flag.String("mode", "", "override FILTER_MODE: front_range or state")
		buffer  = flag.Float64("buffer", -1, "override REGION_BUFFER_NM")
		verbose = flag.Bool("v", false, "list every candidate, including non-matches")
	)
	flag.Parse()

	if err := run(*mode, *buffer, *verbose); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func run(modeOverride string, bufferOverride float64, verbose bool) error {
	cfg, warnings, err := config.Load()
	if err != nil {
		return err
	}
	for _, w := range warnings {
		fmt.Fprintf(os.Stderr, "warning: %s\n", w)
	}

	if modeOverride != "" {
		cfg.FilterMode = config.FilterMode(modeOverride)
		if cfg.FilterMode == config.FilterState {
			cfg.RegionLabel = "Colorado"
		}
	}
	if bufferOverride >= 0 {
		cfg.RegionBufferNM = bufferOverride
	}
	telegram.SetRegionLabel(cfg.RegionLabel)

	// Quiet the library logging; this command's output is the report itself.
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: slog.LevelWarn,
	})))

	var region *geo.Region
	if cfg.FilterMode == config.FilterFrontRange {
		region, err = geo.LoadRegion(cfg.RegionGeoJSONPath, cfg.RegionBufferNM)
		if err != nil {
			return err
		}
	}

	client := faa.NewClient()
	cache := faa.NewDetailCache(client, faa.DefaultCacheTTL)
	f, err := filter.New(cfg.FilterMode, region, cache)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	fmt.Printf("Fetching %s ...\n", faa.ListURL)
	started := time.Now()

	entries, err := client.FetchList(ctx)
	if err != nil {
		return err
	}

	res, err := f.Apply(ctx, entries)
	if err != nil {
		return err
	}

	fmt.Printf("\n%s\n", strings.Repeat("=", 68))
	fmt.Printf("mode=%s  region=%s  buffer=%.1f NM\n",
		cfg.FilterMode, regionName(region), cfg.RegionBufferNM)
	fmt.Printf("%d TFRs nationwide, %d candidates fetched, %d matched  (%.1fs)\n",
		len(entries), len(filter.Candidates(entries)), len(res.Matches),
		time.Since(started).Seconds())
	fmt.Printf("%s\n", strings.Repeat("=", 68))

	for _, e := range res.Errors {
		fmt.Fprintf(os.Stderr, "  soft error: %v\n", e)
	}

	if verbose {
		fmt.Printf("\nCandidates considered:\n")
		for _, e := range filter.Candidates(entries) {
			mark := " "
			if matched(res, e.NotamID) {
				mark = "*"
			}
			fmt.Printf("  %s %-8s %-22s %-3s %s\n",
				mark, e.NotamID, truncate(e.Type, 22), e.State, truncate(e.Description, 60))
		}
	}

	if len(res.Matches) == 0 {
		fmt.Printf("\nNothing over the %s right now. That is a normal result.\n", cfg.RegionLabel)
		fmt.Printf("Try -mode state, or -buffer 25, to widen the net.\n")
		return nil
	}

	now := time.Now().UTC()
	for _, m := range res.Matches {
		fmt.Printf("\n%s\n", strings.Repeat("-", 68))
		fmt.Printf("%s   (%s)\n", m.Entry.NotamID, m.Reason)
		if region != nil {
			fmt.Printf("closest approach: %.1f NM\n", region.ClosestApproachNM(m.TFR.AllShapes()))
		}
		fmt.Printf("fingerprint: %s\n", m.TFR.Fingerprint())
		fmt.Printf("%s\n\n", strings.Repeat("-", 68))
		fmt.Println(unHTML(telegram.FormatNew(m.TFR, now)))
	}

	fmt.Printf("\n%s\n", strings.Repeat("=", 68))
	fmt.Println("Each of these would become one long-lived workflow.")
	fmt.Println("See TUTORIAL.md to build that layer.")
	return nil
}

func matched(res *filter.Result, notamID string) bool {
	for _, m := range res.Matches {
		if m.Entry.NotamID == notamID {
			return true
		}
	}
	return false
}

func regionName(r *geo.Region) string {
	if r == nil {
		return "(none: state mode)"
	}
	return r.Name()
}

// truncate shortens s to n characters, counting runes rather than bytes.
// Slicing a string by byte index can cut through the middle of a multi-byte
// sequence and emit invalid UTF-8, which renders as a replacement glyph.
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// unHTML renders Telegram's HTML markup readably on a terminal. The real
// service sends the markup as-is; this is only so the preview is legible.
func unHTML(s string) string {
	r := strings.NewReplacer(
		"<b>", "", "</b>", "",
		"&amp;", "&", "&lt;", "<", "&gt;", ">", "&#39;", "'", "&#34;", `"`,
	)
	out := r.Replace(s)

	// Collapse <a href="URL">text</a> down to "text: URL".
	for {
		i := strings.Index(out, `<a href="`)
		if i < 0 {
			break
		}
		rest := out[i+len(`<a href="`):]
		j := strings.Index(rest, `">`)
		if j < 0 {
			break
		}
		url := rest[:j]
		rest = rest[j+2:]
		k := strings.Index(rest, "</a>")
		if k < 0 {
			break
		}
		out = out[:i] + rest[:k] + ": " + url + rest[k+len("</a>"):]
	}
	return out
}
