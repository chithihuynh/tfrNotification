package telegram

import (
	"fmt"
	"html"
	"strings"
	"time"

	"github.com/chithihuynh/tfrNotification/internal/faa"
)

// MountainTZ is the only timezone shown to readers. Everything is kept in UTC
// internally and converted exactly once, here at the formatting boundary.
const MountainTZ = "America/Denver"

// mountain is resolved once. If the tzdata is unavailable the service would
// silently render UTC while labelling it MT, which is worse than failing loudly,
// so the error is surfaced through MountainLocation.
var (
	mountain    *time.Location
	mountainErr error
)

func init() {
	mountain, mountainErr = time.LoadLocation(MountainTZ)
}

// MountainLocation returns the America/Denver location, or an error if the
// system has no tzdata. cmd/worker imports time/tzdata so this cannot fail in
// the shipped binary even on a scratch container.
func MountainLocation() (*time.Location, error) {
	if mountainErr != nil {
		return nil, fmt.Errorf("load %s: %w", MountainTZ, mountainErr)
	}
	return mountain, nil
}

// timeLayout renders "Sat Oct 3, 11:00 AM MDT". The MST verb emits whatever
// abbreviation is correct for that instant, so MDT and MST come out right across
// the DST boundary without any special casing.
const timeLayout = "Mon Jan 2, 3:04 PM MST"

// FormatMT converts a UTC instant to Mountain Time for display.
func FormatMT(t time.Time) string {
	loc, err := MountainLocation()
	if err != nil {
		// Degrade to an explicit UTC label rather than mislabelling the zone.
		return t.UTC().Format("Mon Jan 2, 3:04 PM") + " UTC"
	}
	return t.In(loc).Format(timeLayout)
}

// Step names the lifecycle event a message reports. It forms the first part of
// an idempotency key.
//
// Most steps occur at most once per TFR — a TFR is announced once, becomes
// active once, and ends or is cancelled once. For those the step name alone
// identifies the message.
//
// StepUpdated is the exception: the FAA may amend a TFR any number of times,
// and every amendment deserves its own message. It must therefore be qualified
// by something that distinguishes one amendment from the next. A count of
// amendments so far serves; the TFR's content fingerprint does not, because an
// amendment that reverts the TFR to a state it held earlier would reuse an
// earlier key and the message would be dropped.
type Step string

const (
	StepNew       Step = "new"
	StepActive    Step = "active"
	StepUpdated   Step = "updated"
	StepEnded     Step = "ended"
	StepCancelled Step = "cancelled"
	StepOutOfArea Step = "out_of_area"
)

const (
	shortDisclaimer = "⚠️ Unofficial alert. Always verify at tfr.faa.gov."

	// PinnedDisclaimer is posted and pinned once per channel.
	PinnedDisclaimer = "⚠️ <b>Unofficial, automated service.</b> This feed may be delayed, " +
		"incomplete, or wrong. Do not use it for flight planning or navigation. " +
		"Always verify TFRs with official sources: https://tfr.faa.gov and a standard " +
		"FAA pilot briefing (1800wxbrief.com). SkyVector (https://skyvector.com) can be " +
		"used as a visual cross-check."
)

// RegionLabel is the headline suffix, e.g. "New TFR — Front Range".
//
// It is set once at worker start from REGION_LABEL (see SetRegionLabel) and is
// read from workflow code when formatting messages. That is safe only because
// it is cosmetic: it affects message text, never a control-flow decision, so a
// change across a redeploy cannot make a replay diverge. Anything that steers
// the workflow belongs in an activity instead.
var RegionLabel = "Front Range"

// SetRegionLabel configures the headline area name. Call it once, before the
// worker starts polling.
func SetRegionLabel(label string) {
	if label != "" {
		RegionLabel = label
	}
}

// FormatNew builds the root "New TFR" message.
func FormatNew(t *faa.TFR, now time.Time) string {
	var b strings.Builder

	fmt.Fprintf(&b, "%s <b>New TFR — %s</b>\n", EmojiFor(t), esc(RegionLabel))
	fmt.Fprintf(&b, "Type: %s\n", esc(TypeLabel(t)))
	fmt.Fprintf(&b, "Where: %s\n", esc(whereLine(t)))
	fmt.Fprintf(&b, "Area: %s\n", esc(areaLine(t)))
	fmt.Fprintf(&b, "NOTAM: %s\n", esc(t.NotamID))

	// Start line: "Starts:" if still pending, "Status: In effect now" if already running.
	if t.IsActiveAt(now) {
		// FormatMT already appends the MDT/MST label, so no extra zone suffix.
		fmt.Fprintf(&b, "Status: In effect now (since %s)\n", esc(FormatMT(t.Start)))
	} else {
		fmt.Fprintf(&b, "Starts: %s\n", esc(FormatMT(t.Start)))
	}

	b.WriteString(endLine(t))
	b.WriteString(linkLine(t))
	b.WriteString(shortDisclaimer)
	return b.String()
}

// FormatActive is the follow-up posted when a pending TFR reaches its start time.
func FormatActive(t *faa.TFR) string {
	var b strings.Builder
	fmt.Fprintf(&b, "🟢 <b>TFR now ACTIVE</b> — %s\n", esc(shortWhere(t)))
	fmt.Fprintf(&b, "NOTAM: %s\n", esc(t.NotamID))
	fmt.Fprintf(&b, "Area: %s\n", esc(areaLine(t)))
	b.WriteString(endLine(t))
	b.WriteString(linkLine(t))
	return strings.TrimRight(b.String(), "\n")
}

// FormatUpdated is the follow-up posted when a TFR is amended. changes is the
// human-readable diff from TFR.Changes.
func FormatUpdated(t *faa.TFR, changes []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "✏️ <b>TFR updated</b> — %s\n", esc(shortWhere(t)))
	fmt.Fprintf(&b, "NOTAM: %s\n", esc(t.NotamID))
	if len(changes) > 0 {
		fmt.Fprintf(&b, "What changed: %s\n", esc(joinChanges(changes)))
	}
	fmt.Fprintf(&b, "Area: %s\n", esc(areaLine(t)))
	// An amended end time is the thing most worth repeating, so always show it.
	b.WriteString(endLine(t))
	b.WriteString(linkLine(t))
	return strings.TrimRight(b.String(), "\n")
}

// FormatEnded is the follow-up posted when a TFR reaches its expiry time.
func FormatEnded(t *faa.TFR) string {
	return fmt.Sprintf("✅ <b>TFR ended</b> — %s\nNOTAM: %s",
		esc(shortWhere(t)), esc(t.NotamID))
}

// FormatCancelled is the follow-up posted when a TFR leaves the FAA list before
// its scheduled end.
func FormatCancelled(t *faa.TFR) string {
	return fmt.Sprintf("❌ <b>TFR cancelled</b> — Removed from the FAA list before its scheduled end.\n%s\nNOTAM: %s",
		esc(shortWhere(t)), esc(t.NotamID))
}

// FormatOutOfArea is the final reply when an amendment moves a TFR out of the
// region. changes is the human-readable diff from TFR.Changes.
//
// The diff is included because this is the ONLY message the reader gets about
// the amendment: the workflow deliberately does not also post "TFR updated",
// since the change was the mechanism of the departure rather than news in its
// own right. Carrying the reason here keeps that to one notification without
// losing the detail.
//
// changes may be empty — a TFR can leave the region through something Changes
// does not describe — so the line is conditional, as in FormatUpdated.
func FormatOutOfArea(t *faa.TFR, changes []string) string {
	var b strings.Builder

	fmt.Fprintf(&b, "↩️ <b>TFR no longer affects the %s</b>\n", esc(RegionLabel))
	fmt.Fprintf(&b, "NOTAM: %s\n", esc(t.NotamID))

	if len(changes) > 0 {
		fmt.Fprintf(&b, "What changed: %s\n", esc(joinChanges(changes)))
	}

	b.WriteString("The amended area no longer reaches the region. This feed will stop tracking it.\n")

	return strings.TrimRight(b.String(), "\n")
}

// endLine renders the expiry, or says plainly that there is not one. A TFR with
// no end time is common (wildfires run "until further notice") and must never be
// rendered as having ended at the zero time.
func endLine(t *faa.TFR) string {
	if t.HasEnd() {
		return fmt.Sprintf("Expected to end: %s\n", esc(FormatMT(*t.End)))
	}
	return "End time: unknown — check the official FAA page for updates.\n"
}

func linkLine(t *faa.TFR) string {
	url := t.DetailPageURL
	if url == "" {
		url = faa.DetailPageURL(t.NotamID)
	}
	return fmt.Sprintf("🔗 <a href=\"%s\">Official FAA details</a>\n", esc(url))
}

// whereLine is the best available description of location.
func whereLine(t *faa.TFR) string {
	// The list description carries the most readable location, but it also
	// carries the date range, which we render separately. Trim at the first
	// weekday name so "15NM W of Fort Collins, CO, Monday, ..." becomes the
	// location alone.
	if d := trimDatePart(t.Description); d != "" {
		return d
	}
	return shortWhere(t)
}

// shortWhere is a compact "City, ST" used in follow-up messages.
func shortWhere(t *faa.TFR) string {
	switch {
	case t.City != "" && t.State != "":
		return t.City + ", " + t.State
	case t.City != "":
		return t.City
	case t.State != "":
		return t.State
	}
	if d := trimDatePart(t.Description); d != "" {
		return d
	}
	return t.NotamID
}

var weekdays = []string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}

// trimDatePart strips the ", Monday, September 14, 2026 through ..." tail the
// FAA appends to every list description.
func trimDatePart(desc string) string {
	s := strings.TrimSpace(desc)
	if s == "" {
		return ""
	}
	cut := len(s)
	for _, d := range weekdays {
		if i := strings.Index(s, d); i >= 0 && i < cut {
			cut = i
		}
	}
	s = strings.TrimSpace(s[:cut])
	s = strings.TrimRight(s, ",; ")
	return s
}

// areaLine renders the horizontal and vertical extent, e.g.
// "3 NM radius, surface to 3,000 ft AGL".
func areaLine(t *faa.TFR) string {
	if len(t.Areas) == 0 {
		return "area unavailable — see the FAA page"
	}

	horiz := horizontalExtent(t)

	a := t.Areas[0]
	vert := fmt.Sprintf("%s to %s", a.Lower.String(), a.Upper.String())
	if a.Upper.Unlimited {
		vert = fmt.Sprintf("%s and above", a.Lower.String())
	}

	line := horiz + ", " + vert
	if n := len(t.Areas); n > 1 {
		line += fmt.Sprintf(" (%d areas)", n)
	}
	return line
}

func horizontalExtent(t *faa.TFR) string {
	shapes := t.AllShapes()
	if len(shapes) == 0 {
		return "area unavailable"
	}

	// The common case by far: a single circle.
	if len(shapes) == 1 && shapes[0].Kind == faa.ShapeCircle {
		return fmt.Sprintf("%s NM radius", trimFloat(shapes[0].RadiusNM))
	}

	circles, polys := 0, 0
	var maxRadius float64
	for _, s := range shapes {
		switch s.Kind {
		case faa.ShapeCircle:
			circles++
			if s.RadiusNM > maxRadius {
				maxRadius = s.RadiusNM
			}
		case faa.ShapePolygon:
			polys++
		}
	}
	switch {
	case circles > 0 && polys == 0:
		return fmt.Sprintf("%d circles, largest %s NM radius", circles, trimFloat(maxRadius))
	case polys > 0 && circles == 0:
		if polys == 1 {
			return "polygon area"
		}
		return fmt.Sprintf("%d polygon areas", polys)
	default:
		return fmt.Sprintf("%d circles and %d polygon areas", circles, polys)
	}
}

func joinChanges(changes []string) string {
	switch len(changes) {
	case 0:
		return ""
	case 1:
		return changes[0]
	case 2:
		return changes[0] + " and " + changes[1]
	default:
		return strings.Join(changes[:len(changes)-1], ", ") + ", and " + changes[len(changes)-1]
	}
}

func trimFloat(f float64) string {
	return strings.TrimSuffix(fmt.Sprintf("%.1f", f), ".0")
}

// esc escapes text for Telegram's HTML parse mode.
func esc(s string) string { return html.EscapeString(s) }
