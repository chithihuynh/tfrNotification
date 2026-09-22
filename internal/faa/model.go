package faa

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/paulmach/orb"
)

// ListEntry is one element of https://tfr.faa.gov/tfrapi/exportTfrList.
//
// Field names are taken verbatim from a live response; the endpoint returns a
// flat array of objects with exactly these six keys.
type ListEntry struct {
	NotamID      string `json:"notam_id"`
	Type         string `json:"type"`
	Facility     string `json:"facility"`
	State        string `json:"state"`
	Description  string `json:"description"`
	CreationDate string `json:"creation_date"`
}

// NormalizedID converts a NOTAM id into the form used in URLs and workflow ids:
// "6/4614" becomes "6_4614".
func NormalizedID(notamID string) string {
	r := strings.NewReplacer("/", "_", " ", "", "\\", "_")
	return r.Replace(strings.TrimSpace(notamID))
}

// DetailXMLURL is the machine-readable detail document for a NOTAM id.
func DetailXMLURL(notamID string) string {
	return "https://tfr.faa.gov/download/detail_" + NormalizedID(notamID) + ".xml"
}

// DetailPageURL is the human-readable FAA page for a NOTAM id.
func DetailPageURL(notamID string) string {
	return "https://tfr.faa.gov/tfr3/?page=detail_" + NormalizedID(notamID)
}

// AltitudeRef says what an altitude is measured from.
type AltitudeRef string

const (
	// RefAGL is height above ground level, from codeDistVer* == "HEI".
	RefAGL AltitudeRef = "AGL"
	// RefMSL is altitude above mean sea level, from codeDistVer* == "ALT".
	RefMSL AltitudeRef = "MSL"
	// RefFL is a flight level, from codeDistVer* == "STD".
	RefFL AltitudeRef = "FL"
)

// Altitude is one vertical limit of a TFR area.
type Altitude struct {
	// Value is in feet for AGL/MSL, or hundreds of feet for FL.
	Value int         `json:"value"`
	Ref   AltitudeRef `json:"ref"`
	// Unlimited marks an upper limit the NOTAM did not bound.
	Unlimited bool `json:"unlimited"`
}

// IsSurface reports whether this is a surface limit.
//
// A zero value means the surface whichever reference it is paired with: live
// documents code a ground-level floor as both HEI 0 (0 ft AGL) and ALT 0
// (0 ft MSL), and a pilot reads both as "surface". Requiring AGL here renders
// the latter as the literal "0 ft MSL", which no chart or briefing would say.
func (a Altitude) IsSurface() bool { return a.Value == 0 && !a.Unlimited }

// String renders an altitude the way a pilot would read it.
func (a Altitude) String() string {
	switch {
	case a.Unlimited:
		return "unlimited"
	case a.IsSurface():
		return "surface"
	case a.Ref == RefFL:
		return fmt.Sprintf("FL%03d", a.Value)
	default:
		return fmt.Sprintf("%s ft %s", humanInt(a.Value), a.Ref)
	}
}

// ShapeKind distinguishes the two geometry primitives we care about.
type ShapeKind string

const (
	// ShapeCircle is a centre point plus a radius in nautical miles.
	ShapeCircle ShapeKind = "circle"
	// ShapePolygon is a closed ring; arcs are densified into vertices at parse time.
	ShapePolygon ShapeKind = "polygon"
)

// Shape is one piece of a TFR's horizontal extent.
//
// Circles are deliberately kept as centre+radius rather than being densified:
// the overlap test compares the radius against the geodesic distance from the
// centre to the region, so a circle centred outside the region whose radius
// reaches in is still caught. Densifying first would lose that precision.
type Shape struct {
	Kind ShapeKind `json:"kind"`

	// Circle fields, set when Kind == ShapeCircle. Center is orb order: lon, lat.
	Center   orb.Point `json:"center,omitempty"`
	RadiusNM float64   `json:"radius_nm,omitempty"`

	// Polygon field, set when Kind == ShapePolygon. Closed (first == last).
	Ring orb.Ring `json:"ring,omitempty"`
}

// Area is one TFRAreaGroup: a set of shapes sharing vertical limits and a schedule.
type Area struct {
	Name   string    `json:"name"`
	Lower  Altitude  `json:"lower"`
	Upper  Altitude  `json:"upper"`
	Shapes []Shape   `json:"shapes"`
	Start  time.Time `json:"start,omitempty"`
	// End is nil when the area has no scheduled end.
	End *time.Time `json:"end,omitempty"`
}

// TFR is the parsed, domain-level view of one temporary flight restriction.
type TFR struct {
	NotamID  string `json:"notam_id"`
	Facility string `json:"facility"`
	// Type is the FAA list category, e.g. "HAZARDS", "VIP", "AIR SHOWS/SPORTS".
	Type string `json:"type"`
	// CFR is the regulation cited in TfrNot/codeType, e.g. "91.137(a)(1)".
	CFR string `json:"cfr"`

	City  string `json:"city"`
	State string `json:"state"`
	// Description is the list entry's description, which reads better than
	// anything reconstructable from the XML.
	Description string `json:"description"`

	Issued time.Time `json:"issued"`
	Start  time.Time `json:"start"`
	// End is nil when the NOTAM carries no expiry: "until further notice".
	// Callers must treat nil as "runs until removed from the FAA list", never
	// as the zero time.
	End *time.Time `json:"end,omitempty"`

	Areas []Area `json:"areas"`

	DetailPageURL string `json:"detail_page_url"`
}

// HasEnd reports whether the TFR has a known expiry time.
func (t *TFR) HasEnd() bool { return t.End != nil && !t.End.IsZero() }

// IsActiveAt reports whether the TFR is in effect at the given instant.
func (t *TFR) IsActiveAt(now time.Time) bool {
	if now.Before(t.Start) {
		return false
	}
	if t.HasEnd() && !now.Before(*t.End) {
		return false
	}
	return true
}

// AllShapes flattens every area's shapes into one slice.
func (t *TFR) AllShapes() []Shape {
	var out []Shape
	for _, a := range t.Areas {
		out = append(out, a.Shapes...)
	}
	return out
}

// Fingerprint is a stable hash of everything a subscriber would want to hear
// about if it changed: the times, the vertical limits and the geometry. The
// poller compares it to decide whether a re-fetched TFR counts as "modified".
func (t *TFR) Fingerprint() string {
	var b strings.Builder
	fmt.Fprintf(&b, "start=%d;", t.Start.UTC().Unix())
	if t.HasEnd() {
		fmt.Fprintf(&b, "end=%d;", t.End.UTC().Unix())
	} else {
		b.WriteString("end=none;")
	}
	fmt.Fprintf(&b, "cfr=%s;", t.CFR)

	// Areas are hashed order-independently so that a reordering in the source
	// XML does not read as a modification.
	parts := make([]string, 0, len(t.Areas))
	for _, a := range t.Areas {
		var ab strings.Builder
		fmt.Fprintf(&ab, "lo=%d/%s,hi=%d/%s/%t;", a.Lower.Value, a.Lower.Ref,
			a.Upper.Value, a.Upper.Ref, a.Upper.Unlimited)
		shapes := make([]string, 0, len(a.Shapes))
		for _, s := range a.Shapes {
			switch s.Kind {
			case ShapeCircle:
				shapes = append(shapes, fmt.Sprintf("c:%.6f,%.6f,%.4f",
					s.Center.Lon(), s.Center.Lat(), s.RadiusNM))
			case ShapePolygon:
				var pb strings.Builder
				pb.WriteString("p:")
				for _, p := range s.Ring {
					fmt.Fprintf(&pb, "%.6f,%.6f|", p.Lon(), p.Lat())
				}
				shapes = append(shapes, pb.String())
			}
		}
		sort.Strings(shapes)
		ab.WriteString(strings.Join(shapes, "&"))
		parts = append(parts, ab.String())
	}
	sort.Strings(parts)
	b.WriteString(strings.Join(parts, "#"))

	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:8])
}

// Changes describes, in plain language, how prev differs from t. It returns nil
// when nothing subscriber-visible changed.
func (t *TFR) Changes(prev *TFR) []string {
	if prev == nil {
		return nil
	}
	var out []string

	if !t.Start.Equal(prev.Start) {
		out = append(out, "start time changed")
	}
	switch {
	case prev.HasEnd() && !t.HasEnd():
		out = append(out, "end time removed (now until further notice)")
	case !prev.HasEnd() && t.HasEnd():
		out = append(out, "an end time was added")
	case prev.HasEnd() && t.HasEnd() && !t.End.Equal(*prev.End):
		out = append(out, "end time changed")
	}

	if oldTop, newTop := topAltitude(prev), topAltitude(t); oldTop != newTop {
		out = append(out, fmt.Sprintf("ceiling changed from %s to %s", oldTop, newTop))
	}

	oldR, newR := maxRadiusNM(prev), maxRadiusNM(t)
	if oldR > 0 && newR > 0 && !floatsClose(oldR, newR, 0.01) {
		verb := "grew"
		if newR < oldR {
			verb = "shrank"
		}
		out = append(out, fmt.Sprintf("area %s from %s to %s NM radius",
			verb, trimFloat(oldR), trimFloat(newR)))
	}

	if n, p := len(t.Areas), len(prev.Areas); n != p {
		out = append(out, fmt.Sprintf("number of areas changed from %d to %d", p, n))
	}

	if len(out) == 0 && t.Fingerprint() != prev.Fingerprint() {
		out = append(out, "area boundary changed")
	}
	return out
}

func topAltitude(t *TFR) string {
	best := Altitude{}
	found := false
	for _, a := range t.Areas {
		if a.Upper.Unlimited {
			return "unlimited"
		}
		if !found || a.Upper.Value > best.Value {
			best, found = a.Upper, true
		}
	}
	if !found {
		return "unknown"
	}
	return best.String()
}

func maxRadiusNM(t *TFR) float64 {
	var max float64
	for _, s := range t.AllShapes() {
		if s.Kind == ShapeCircle && s.RadiusNM > max {
			max = s.RadiusNM
		}
	}
	return max
}

func floatsClose(a, b, tol float64) bool {
	d := a - b
	return d < tol && d > -tol
}

func trimFloat(f float64) string {
	s := fmt.Sprintf("%.1f", f)
	return strings.TrimSuffix(s, ".0")
}

// humanInt renders 12000 as "12,000".
func humanInt(n int) string {
	s := fmt.Sprintf("%d", n)
	if n < 0 {
		return "-" + humanInt(-n)
	}
	if len(s) <= 3 {
		return s
	}
	var out []byte
	for i, c := range []byte(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, c)
	}
	return string(out)
}
