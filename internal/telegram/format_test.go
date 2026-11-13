package telegram

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chithihuynh/tfrNotification/internal/faa"
)

func loadTFR(t *testing.T, fixture string, entry faa.ListEntry) *faa.TFR {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "faa", "testdata", fixture))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	tfr, err := faa.ParseDetail(data, entry)
	if err != nil {
		t.Fatalf("parse fixture %s: %v", fixture, err)
	}
	return tfr
}

func wildfire(t *testing.T) *faa.TFR {
	return loadTFR(t, "detail_6_5678_wildfire.xml", faa.ListEntry{
		NotamID: "6/5678", Type: "HAZARDS", Facility: "ZDV", State: "CO",
		Description: "15NM W of Fort Collins, CO, Tuesday, September 22, 2026 through Monday, September 28, 2026 UTC",
	})
}

func football(t *testing.T) *faa.TFR {
	return loadTFR(t, "detail_6_1234_football.xml", faa.ListEntry{
		NotamID: "6/1234", Type: "SECURITY", Facility: "ZDV", State: "CO",
		Description: "Folsom Field Stadium, Boulder, CO, Saturday, October 3, 2026 through Saturday, October 3, 2026 UTC",
	})
}

// --- Mountain Time rendering ----------------------------------------------

func TestFormatMTUsesMountainTime(t *testing.T) {
	// 2026-10-03 17:00Z is 11:00 AM MDT.
	got := FormatMT(time.Date(2026, 10, 3, 17, 0, 0, 0, time.UTC))
	want := "Sat Oct 3, 11:00 AM MDT"
	if got != want {
		t.Errorf("FormatMT = %q, want %q", got, want)
	}
}

// The same TFR straddling the end of DST must render MDT on one line and MST on
// the other. In 2026 the change is 02:00 MDT on Sunday November 1.
func TestFormatMTAcrossDSTBoundary(t *testing.T) {
	tfr := loadTFR(t, "detail_6_1235_football_dst.xml", faa.ListEntry{
		NotamID: "6/1235", Type: "SECURITY", State: "CO",
		Description: "Folsom Field Stadium, Boulder, CO, Sunday, November 1, 2026 UTC",
	})

	start := FormatMT(tfr.Start)
	if !strings.HasSuffix(start, "MDT") {
		t.Errorf("start rendered as %q, want a time labelled MDT (before the change)", start)
	}
	if !strings.Contains(start, "1:00 AM") {
		t.Errorf("start rendered as %q, want 1:00 AM", start)
	}

	end := FormatMT(*tfr.End)
	if !strings.HasSuffix(end, "MST") {
		t.Errorf("end rendered as %q, want a time labelled MST (after the change)", end)
	}
	if !strings.Contains(end, "8:00 AM") {
		t.Errorf("end rendered as %q, want 8:00 AM", end)
	}
}

// No message may ever show a UTC time to a reader.
func TestMessagesShowMountainTimeOnly(t *testing.T) {
	tfr := football(t)
	msg := FormatNew(tfr, time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC))

	if strings.Contains(msg, "UTC") {
		t.Errorf("message leaked a UTC time:\n%s", msg)
	}
	if !strings.Contains(msg, "MDT") && !strings.Contains(msg, "MST") {
		t.Errorf("message has no Mountain Time label:\n%s", msg)
	}
}

// --- New TFR message -------------------------------------------------------

func TestFormatNewWildfireAlreadyActive(t *testing.T) {
	tfr := wildfire(t)
	// One hour after it started.
	now := tfr.Start.Add(time.Hour)
	msg := FormatNew(tfr, now)

	if !strings.HasPrefix(msg, EmojiFire) {
		t.Errorf("wildfire message should lead with %s:\n%s", EmojiFire, msg)
	}
	if !strings.Contains(msg, "In effect now (since ") {
		t.Errorf("an already-active TFR must say so:\n%s", msg)
	}
	if !strings.Contains(msg, "MDT") {
		t.Errorf("the 'since' time must be Mountain Time:\n%s", msg)
	}
	if !strings.Contains(msg, "End time: unknown — check the official FAA page for updates.") {
		t.Errorf("a TFR with no end must say the end is unknown:\n%s", msg)
	}
	if strings.Contains(msg, "Expected to end") {
		t.Errorf("a TFR with no end must not claim one:\n%s", msg)
	}
	// It must never render the zero time.
	if strings.Contains(msg, "0001") || strings.Contains(msg, "Jan 1, 12:00 AM") {
		t.Errorf("message rendered a zero time:\n%s", msg)
	}

	if !strings.Contains(msg, "NOTAM: 6/5678") {
		t.Errorf("missing NOTAM id:\n%s", msg)
	}
	if !strings.Contains(msg, "5 NM radius") {
		t.Errorf("missing radius:\n%s", msg)
	}
	if !strings.Contains(msg, "surface to 12,000 ft MSL") {
		t.Errorf("missing altitude band:\n%s", msg)
	}
	if !strings.Contains(msg, "Hazards (Wildfire, 91.137)") {
		t.Errorf("missing the wildfire type label:\n%s", msg)
	}
	if !strings.Contains(msg, "tfr.faa.gov/tfr3/?page=detail_6_5678") {
		t.Errorf("missing the official FAA link:\n%s", msg)
	}
	if !strings.Contains(msg, shortDisclaimer) {
		t.Errorf("missing the short disclaimer:\n%s", msg)
	}
}

func TestFormatNewFootballPending(t *testing.T) {
	tfr := football(t)
	// Two days before it starts.
	now := tfr.Start.Add(-48 * time.Hour)
	msg := FormatNew(tfr, now)

	if !strings.HasPrefix(msg, EmojiSports) {
		t.Errorf("stadium message should lead with %s:\n%s", EmojiSports, msg)
	}
	if !strings.Contains(msg, "Starts: Sat Oct 3, 11:00 AM MDT") {
		t.Errorf("missing or wrong start line:\n%s", msg)
	}
	if strings.Contains(msg, "In effect now") {
		t.Errorf("a pending TFR must not claim to be in effect:\n%s", msg)
	}
	if !strings.Contains(msg, "Expected to end: Sat Oct 3, 5:30 PM MDT") {
		t.Errorf("missing or wrong end line:\n%s", msg)
	}
	if !strings.Contains(msg, "3 NM radius, surface to 3,000 ft AGL") {
		t.Errorf("missing or wrong area line:\n%s", msg)
	}
}

// --- Follow-ups ------------------------------------------------------------

func TestFollowUpMessages(t *testing.T) {
	tfr := football(t)

	active := FormatActive(tfr)
	if !strings.Contains(active, "TFR now ACTIVE") || !strings.HasPrefix(active, "🟢") {
		t.Errorf("active message wrong:\n%s", active)
	}

	updated := FormatUpdated(tfr, []string{"end time changed", "area grew from 3 to 5 NM radius"})
	if !strings.Contains(updated, "TFR updated") || !strings.HasPrefix(updated, "✏️") {
		t.Errorf("updated message wrong:\n%s", updated)
	}
	if !strings.Contains(updated, "What changed: end time changed and area grew from 3 to 5 NM radius") {
		t.Errorf("updated message should list what changed:\n%s", updated)
	}
	// A modification that moves the end time must show the new one.
	if !strings.Contains(updated, "Expected to end:") {
		t.Errorf("updated message should restate the end time:\n%s", updated)
	}

	ended := FormatEnded(tfr)
	if !strings.Contains(ended, "TFR ended") || !strings.HasPrefix(ended, "✅") {
		t.Errorf("ended message wrong:\n%s", ended)
	}

	cancelled := FormatCancelled(tfr)
	if !strings.Contains(cancelled, "TFR cancelled") || !strings.HasPrefix(cancelled, "❌") {
		t.Errorf("cancelled message wrong:\n%s", cancelled)
	}
	if !strings.Contains(cancelled, "Removed from the FAA list before its scheduled end.") {
		t.Errorf("cancelled message should explain why:\n%s", cancelled)
	}

	out := FormatOutOfArea(tfr, []string{"area shrank from 12 to 3 NM radius"})
	if !strings.Contains(out, "no longer affects the Front Range") {
		t.Errorf("out-of-area message wrong:\n%s", out)
	}
	// This is the reader's only message about the amendment, so it has to say
	// how the TFR left, not just that it did.
	if !strings.Contains(out, "What changed: area shrank from 12 to 3 NM radius") {
		t.Errorf("out-of-area message should explain how it left:\n%s", out)
	}

	// changes may be empty, because a TFR can leave the region through
	// something Changes() does not describe. The line must be omitted rather
	// than left dangling with nothing after the colon.
	bare := FormatOutOfArea(tfr, nil)
	if strings.Contains(bare, "What changed") {
		t.Errorf("out-of-area message should omit the line when there is nothing to say:\n%s", bare)
	}
	if !strings.Contains(bare, "no longer affects the Front Range") {
		t.Errorf("out-of-area message wrong with no changes:\n%s", bare)
	}
}

func TestJoinChanges(t *testing.T) {
	cases := []struct {
		in   []string
		want string
	}{
		{nil, ""},
		{[]string{"a"}, "a"},
		{[]string{"a", "b"}, "a and b"},
		{[]string{"a", "b", "c"}, "a, b, and c"},
	}
	for _, tc := range cases {
		if got := joinChanges(tc.in); got != tc.want {
			t.Errorf("joinChanges(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// --- Escaping --------------------------------------------------------------

// The feed is not a trusted source of HTML. Anything that looks like markup must
// be escaped or Telegram will reject the message (or worse, render it).
func TestHTMLEscaping(t *testing.T) {
	tfr := wildfire(t)
	tfr.Description = `Fire <b>near</b> "Smith & Jones" ranch, CO, Tuesday, September 22, 2026 UTC`
	tfr.City = `O'Brien & Sons <test>`

	msg := FormatNew(tfr, tfr.Start.Add(time.Hour))

	if strings.Contains(msg, "<b>near</b>") {
		t.Errorf("description markup was not escaped:\n%s", msg)
	}
	if strings.Contains(msg, "<test>") {
		t.Errorf("city markup was not escaped:\n%s", msg)
	}
	if !strings.Contains(msg, "&amp;") {
		t.Errorf("ampersand was not escaped:\n%s", msg)
	}
	// Our own intentional markup must survive.
	if !strings.Contains(msg, "<b>New TFR") {
		t.Errorf("the message's own bold tag was escaped:\n%s", msg)
	}
	if !strings.Contains(msg, `<a href="`) {
		t.Errorf("the link tag was escaped:\n%s", msg)
	}
}

func TestTrimDatePart(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"15NM W of Fort Collins, CO, Tuesday, September 22, 2026 UTC", "15NM W of Fort Collins, CO"},
		{"Middleburg, VA, Tuesday, September 22, 2026 Local", "Middleburg, VA"},
		{"Bonner Springs, KS, Saturday, September 26, 2026 UTC", "Bonner Springs, KS"},
		{"No date here", "No date here"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := trimDatePart(tc.in); got != tc.want {
			t.Errorf("trimDatePart(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestAreaLineVariants(t *testing.T) {
	// Multiple circles.
	multi := &faa.TFR{Areas: []faa.Area{{
		Lower:  faa.Altitude{Value: 0, Ref: faa.RefAGL},
		Upper:  faa.Altitude{Value: 5000, Ref: faa.RefMSL},
		Shapes: []faa.Shape{{Kind: faa.ShapeCircle, RadiusNM: 3}, {Kind: faa.ShapeCircle, RadiusNM: 7}},
	}}}
	if got := areaLine(multi); !strings.Contains(got, "2 circles, largest 7 NM radius") {
		t.Errorf("areaLine = %q", got)
	}

	// Unlimited ceiling.
	unl := &faa.TFR{Areas: []faa.Area{{
		Lower:  faa.Altitude{Value: 0, Ref: faa.RefAGL},
		Upper:  faa.Altitude{Unlimited: true},
		Shapes: []faa.Shape{{Kind: faa.ShapeCircle, RadiusNM: 4}},
	}}}
	if got := areaLine(unl); !strings.Contains(got, "surface and above") {
		t.Errorf("areaLine = %q", got)
	}

	// No geometry at all should degrade gracefully rather than panic.
	if got := areaLine(&faa.TFR{}); got == "" {
		t.Error("areaLine should return something for a TFR with no areas")
	}
}

func TestPinnedDisclaimerContent(t *testing.T) {
	for _, want := range []string{
		"Unofficial, automated service",
		"Do not use it for flight planning or navigation",
		"https://tfr.faa.gov",
		"1800wxbrief.com",
		"https://skyvector.com",
	} {
		if !strings.Contains(PinnedDisclaimer, want) {
			t.Errorf("pinned disclaimer is missing %q", want)
		}
	}
}
