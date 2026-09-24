package faa

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func load(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return b
}

func mustParse(t *testing.T, name string, entry ListEntry) *TFR {
	t.Helper()
	tfr, err := ParseDetail(load(t, name), entry)
	if err != nil {
		t.Fatalf("ParseDetail(%s): %v", name, err)
	}
	return tfr
}

// The real captured document is the anchor: if the FAA changes its schema, this
// is the test that should fail first.
func TestParseRealDetail(t *testing.T) {
	entry := ListEntry{
		NotamID:     "6/4614",
		Type:        "VIP",
		Facility:    "ZDC",
		State:       "VA",
		Description: "Middleburg, VA, Tuesday, September 22, 2026 through Wednesday, September 23, 2026 Local",
	}
	tfr := mustParse(t, "detail_6_4614.xml", entry)

	if tfr.NotamID != "6/4614" {
		t.Errorf("NotamID = %q, want 6/4614", tfr.NotamID)
	}
	if tfr.CFR != "91.141" {
		t.Errorf("CFR = %q, want 91.141", tfr.CFR)
	}
	if tfr.City != "Middleburg" {
		t.Errorf("City = %q, want Middleburg", tfr.City)
	}
	if tfr.State != "VA" {
		t.Errorf("State = %q, want VA", tfr.State)
	}

	wantStart := time.Date(2026, 9, 22, 19, 45, 0, 0, time.UTC)
	if !tfr.Start.Equal(wantStart) {
		t.Errorf("Start = %v, want %v", tfr.Start, wantStart)
	}
	wantEnd := time.Date(2026, 9, 23, 23, 0, 0, 0, time.UTC)
	if !tfr.HasEnd() || !tfr.End.Equal(wantEnd) {
		t.Errorf("End = %v, want %v", tfr.End, wantEnd)
	}

	if len(tfr.Areas) != 1 {
		t.Fatalf("got %d areas, want 1", len(tfr.Areas))
	}
	a := tfr.Areas[0]
	if a.Lower.Value != 0 || a.Lower.Ref != RefAGL {
		t.Errorf("lower = %+v, want surface AGL", a.Lower)
	}
	if a.Upper.Value != 4999 || a.Upper.Ref != RefAGL {
		t.Errorf("upper = %+v, want 4999 AGL", a.Upper)
	}

	// The document carries both a 5 NM CIR primitive in aseShapes and a 37-point
	// densified ring in abdMergedArea. The parser must prefer the primitive so
	// the circle stays a circle.
	shapes := tfr.AllShapes()
	if len(shapes) != 1 {
		t.Fatalf("got %d shapes, want 1 (the CIR primitive, not the merged ring)", len(shapes))
	}
	s := shapes[0]
	if s.Kind != ShapeCircle {
		t.Fatalf("shape kind = %v, want circle", s.Kind)
	}
	if math.Abs(s.RadiusNM-5.0) > 1e-9 {
		t.Errorf("radius = %v, want 5.0 NM", s.RadiusNM)
	}
	if math.Abs(s.Center.Lat()-38.96472222) > 1e-6 || math.Abs(s.Center.Lon()+77.75583333) > 1e-6 {
		t.Errorf("center = %v, want (-77.75583333, 38.96472222)", s.Center)
	}
}

// A missing <dateExpire> means "until further notice". It must never come back
// as the zero time, which would make the TFR look long expired.
func TestParseWildfireNoEndTime(t *testing.T) {
	tfr := mustParse(t, "detail_6_5678_wildfire.xml", ListEntry{
		NotamID: "6/5678", Type: "HAZARDS", Facility: "ZDV", State: "CO",
		Description: "15NM W of Fort Collins, CO, Tuesday, September 22, 2026 UTC",
	})

	if tfr.HasEnd() {
		t.Fatalf("HasEnd() = true, want false for a TFR with no dateExpire (End = %v)", tfr.End)
	}
	if tfr.End != nil {
		t.Errorf("End = %v, want nil rather than a zero time", tfr.End)
	}

	wantStart := time.Date(2026, 9, 22, 15, 40, 0, 0, time.UTC)
	if !tfr.Start.Equal(wantStart) {
		t.Errorf("Start = %v, want %v", tfr.Start, wantStart)
	}

	// Such a TFR is active at any instant after its start, forever.
	if !tfr.IsActiveAt(wantStart.Add(365 * 24 * time.Hour)) {
		t.Error("a TFR with no end time should still be active a year later")
	}
	if tfr.IsActiveAt(wantStart.Add(-time.Minute)) {
		t.Error("a TFR should not be active before its start")
	}

	if tfr.CFR != "91.137(a)(1)" {
		t.Errorf("CFR = %q, want 91.137(a)(1)", tfr.CFR)
	}
	// "FORT COLLINS" in the feed should be normalised for display.
	if tfr.City != "Fort Collins" {
		t.Errorf("City = %q, want %q", tfr.City, "Fort Collins")
	}

	a := tfr.Areas[0]
	if a.Upper.Value != 12000 || a.Upper.Ref != RefMSL {
		t.Errorf("upper = %+v, want 12000 MSL", a.Upper)
	}
	if !a.Lower.IsSurface() {
		t.Errorf("lower = %+v, want surface", a.Lower)
	}
}

// An empty <dateExpire></dateExpire> must be treated the same as an absent one.
func TestParseEmptyDateExpire(t *testing.T) {
	raw := load(t, "detail_6_5678_wildfire.xml")
	withEmpty := injectAfter(t, string(raw),
		"<dateEffective>2026-09-22T15:40:00</dateEffective>",
		"\n        <dateExpire></dateExpire>")

	tfr, err := ParseDetail([]byte(withEmpty), ListEntry{NotamID: "6/5678"})
	if err != nil {
		t.Fatalf("ParseDetail with empty dateExpire: %v", err)
	}
	if tfr.HasEnd() {
		t.Errorf("empty <dateExpire> produced End = %v, want no end", tfr.End)
	}
}

func TestParseFootballTimes(t *testing.T) {
	tfr := mustParse(t, "detail_6_1234_football.xml", ListEntry{
		NotamID: "6/1234", Type: "SECURITY", Facility: "ZDV", State: "CO",
		Description: "Folsom Field Stadium, Boulder, CO, Saturday, October 3, 2026 UTC",
	})

	wantStart := time.Date(2026, 10, 3, 17, 0, 0, 0, time.UTC)
	wantEnd := time.Date(2026, 10, 3, 23, 30, 0, 0, time.UTC)
	if !tfr.Start.Equal(wantStart) {
		t.Errorf("Start = %v, want %v", tfr.Start, wantStart)
	}
	if !tfr.HasEnd() || !tfr.End.Equal(wantEnd) {
		t.Errorf("End = %v, want %v", tfr.End, wantEnd)
	}
	// Timestamps in the feed carry no zone suffix but are UTC.
	if tfr.Start.Location() != time.UTC {
		t.Errorf("Start location = %v, want UTC", tfr.Start.Location())
	}

	s := tfr.AllShapes()[0]
	if s.Kind != ShapeCircle || math.Abs(s.RadiusNM-3.0) > 1e-9 {
		t.Errorf("shape = %+v, want a 3 NM circle", s)
	}
	a := tfr.Areas[0]
	if a.Upper.Value != 3000 || a.Upper.Ref != RefAGL {
		t.Errorf("upper = %+v, want 3000 AGL", a.Upper)
	}
}

// Arcs must be densified into vertices so that polygon tests have something to
// work with.
func TestParseArcIsDensified(t *testing.T) {
	tfr := mustParse(t, "detail_6_9004_arc.xml", ListEntry{NotamID: "6/9004"})

	shapes := tfr.AllShapes()
	if len(shapes) != 1 {
		t.Fatalf("got %d shapes, want 1", len(shapes))
	}
	s := shapes[0]
	if s.Kind != ShapePolygon {
		t.Fatalf("shape kind = %v, want polygon", s.Kind)
	}
	// Three source vertices plus the arc's intermediate points. A 180-degree
	// sweep at 5-degree steps adds roughly 35 of them.
	if len(s.Ring) < 20 {
		t.Errorf("ring has %d points, want the arc densified into many more", len(s.Ring))
	}
	if s.Ring[0] != s.Ring[len(s.Ring)-1] {
		t.Error("ring is not closed")
	}

	// The arc sweeps about 39.75N 104.99W at a 5 NM radius, so every densified
	// point must sit roughly that far from the centre. One degree of latitude is
	// 60 NM, so 5 NM is about 0.083 degrees.
	const centerLat, centerLon = 39.75, -104.99
	for i, p := range s.Ring {
		dLat := (p.Lat() - centerLat) * 60
		dLon := (p.Lon() - centerLon) * 60 * 0.768 // cos(39.75 degrees)
		d := math.Hypot(dLat, dLon)
		if d > 5.5 {
			t.Errorf("ring point %d is %.2f NM from the arc centre, want at most about 5", i, d)
		}
	}
}

// The regression test for the bug live data found: a CWA element that carries
// only an arc centre, with no geoLat/geoLong of its own. The original parser
// called avxPoint() on every element before looking at its codeType and failed
// with "geoLat: empty coordinate", which dropped the whole NOTAM.
func TestParseArcWithoutOwnVertex(t *testing.T) {
	tfr := mustParse(t, "detail_6_5408_arc.xml", ListEntry{
		NotamID: "6/5408", Type: "SECURITY", Facility: "ZAB", State: "AZ",
	})

	shapes := tfr.AllShapes()
	if len(shapes) != 1 {
		t.Fatalf("got %d shapes, want 1", len(shapes))
	}
	s := shapes[0]
	if s.Kind != ShapePolygon {
		t.Fatalf("shape kind = %v, want polygon", s.Kind)
	}

	// Two straight vertices plus a densified 8 NM arc: far more than 3 points.
	if len(s.Ring) < 20 {
		t.Errorf("ring has %d points; the arc should have been densified into many more",
			len(s.Ring))
	}
	if s.Ring[0] != s.Ring[len(s.Ring)-1] {
		t.Error("ring is not closed")
	}

	// Every densified point should sit about 8 NM from the arc centre at
	// 31.5775N 110.34944W. One degree of latitude is 60 NM.
	const centerLat, centerLon = 31.5775, -110.34944444
	arcPoints := 0
	for _, p := range s.Ring {
		dLat := (p.Lat() - centerLat) * 60
		dLon := (p.Lon() - centerLon) * 60 * math.Cos(centerLat*math.Pi/180)
		d := math.Hypot(dLat, dLon)
		if d > 7.5 && d < 8.5 {
			arcPoints++
		}
		if d > 9 {
			t.Errorf("point %v is %.2f NM from the arc centre, further than the 8 NM radius",
				p, d)
		}
	}
	if arcPoints < 15 {
		t.Errorf("only %d points sit on the 8 NM arc, want most of them", arcPoints)
	}
}

func TestParsePolygonShape(t *testing.T) {
	tfr := mustParse(t, "detail_6_9003_polygon.xml", ListEntry{NotamID: "6/9003"})
	s := tfr.AllShapes()[0]
	if s.Kind != ShapePolygon {
		t.Fatalf("shape kind = %v, want polygon", s.Kind)
	}
	if len(s.Ring) != 5 {
		t.Errorf("ring has %d points, want 5 (4 corners plus the closing point)", len(s.Ring))
	}
	if s.Ring[0] != s.Ring[len(s.Ring)-1] {
		t.Error("ring is not closed")
	}
}

func TestParseDetailErrors(t *testing.T) {
	t.Run("not xml", func(t *testing.T) {
		if _, err := ParseDetail([]byte("this is not xml at all"), ListEntry{}); err == nil {
			t.Error("want an error for non-XML input")
		}
	})
	t.Run("no Not element", func(t *testing.T) {
		doc := `<?xml version="1.0"?><XNOTAM-Update><Group></Group></XNOTAM-Update>`
		if _, err := ParseDetail([]byte(doc), ListEntry{}); err == nil {
			t.Error("want an error when the document has no <Not>")
		}
	})
	t.Run("no geometry", func(t *testing.T) {
		doc := `<?xml version="1.0"?><XNOTAM-Update><Group><Add><Not>
			<dateEffective>2026-01-01T00:00:00</dateEffective>
			<TfrNot><codeType>91.137</codeType><TFRAreaGroup>
			<aseTFRArea><txtName>Area A</txtName></aseTFRArea>
			</TFRAreaGroup></TfrNot></Not></Add></Group></XNOTAM-Update>`
		if _, err := ParseDetail([]byte(doc), ListEntry{NotamID: "6/1"}); err == nil {
			t.Error("want an error when an area has no usable geometry")
		}
	})
}

func TestListEntryDecoding(t *testing.T) {
	var entries []ListEntry
	if err := json.Unmarshal(load(t, "list_sample.json"), &entries); err != nil {
		t.Fatalf("decode list fixture: %v", err)
	}
	if len(entries) != 7 {
		t.Fatalf("got %d entries, want 7", len(entries))
	}

	first := entries[0]
	if first.NotamID != "6/4614" || first.Type != "VIP" ||
		first.Facility != "ZDC" || first.State != "VA" ||
		first.CreationDate != "09/22/2026" {
		t.Errorf("first entry decoded incorrectly: %+v", first)
	}
}

func TestNormalizedIDAndURLs(t *testing.T) {
	if got := NormalizedID("6/7491"); got != "6_7491" {
		t.Errorf("NormalizedID = %q, want 6_7491", got)
	}
	if got := DetailXMLURL("6/7491"); got != "https://tfr.faa.gov/download/detail_6_7491.xml" {
		t.Errorf("DetailXMLURL = %q", got)
	}
	if got := DetailPageURL("6/7491"); got != "https://tfr.faa.gov/tfr3/?page=detail_6_7491" {
		t.Errorf("DetailPageURL = %q", got)
	}
}

// Fingerprint must be stable across reparses and must move when the geometry does.
func TestFingerprint(t *testing.T) {
	entry := ListEntry{NotamID: "6/5678"}
	a := mustParse(t, "detail_6_5678_wildfire.xml", entry)
	b := mustParse(t, "detail_6_5678_wildfire.xml", entry)

	if a.Fingerprint() != b.Fingerprint() {
		t.Error("the same document produced two different fingerprints")
	}

	grown := mustParse(t, "detail_6_5678_wildfire.xml", entry)
	grown.Areas[0].Shapes[0].RadiusNM = 9
	if grown.Fingerprint() == a.Fingerprint() {
		t.Error("changing the radius did not change the fingerprint")
	}

	rescheduled := mustParse(t, "detail_6_5678_wildfire.xml", entry)
	end := a.Start.Add(48 * time.Hour)
	rescheduled.End = &end
	if rescheduled.Fingerprint() == a.Fingerprint() {
		t.Error("adding an end time did not change the fingerprint")
	}
}

func TestChanges(t *testing.T) {
	entry := ListEntry{NotamID: "6/5678"}
	prev := mustParse(t, "detail_6_5678_wildfire.xml", entry)

	next := mustParse(t, "detail_6_5678_wildfire.xml", entry)
	next.Areas[0].Shapes[0].RadiusNM = 9

	changes := next.Changes(prev)
	if len(changes) == 0 {
		t.Fatal("want at least one reported change")
	}
	if !containsSubstr(changes, "grew") {
		t.Errorf("changes = %v, want one mentioning growth", changes)
	}

	if got := prev.Changes(nil); got != nil {
		t.Errorf("Changes(nil) = %v, want nil", got)
	}
	if got := prev.Changes(prev); len(got) != 0 {
		t.Errorf("Changes against itself = %v, want none", got)
	}
}

func TestAltitudeString(t *testing.T) {
	cases := []struct {
		alt  Altitude
		want string
	}{
		{Altitude{Value: 0, Ref: RefAGL}, "surface"},
		// Live documents code a ground-level floor as ALT 0 as well as HEI 0.
		// Both mean the surface; "0 ft MSL" is not how anyone reads it.
		{Altitude{Value: 0, Ref: RefMSL}, "surface"},
		{Altitude{Value: 3000, Ref: RefAGL}, "3,000 ft AGL"},
		{Altitude{Value: 12000, Ref: RefMSL}, "12,000 ft MSL"},
		{Altitude{Value: 180, Ref: RefFL}, "FL180"},
		{Altitude{Unlimited: true}, "unlimited"},
	}
	for _, tc := range cases {
		if got := tc.alt.String(); got != tc.want {
			t.Errorf("Altitude%+v.String() = %q, want %q", tc.alt, got, tc.want)
		}
	}
}

// --- helpers ---------------------------------------------------------------

func injectAfter(t *testing.T, doc, anchor, insert string) string {
	t.Helper()
	i := indexOf(doc, anchor)
	if i < 0 {
		t.Fatalf("anchor %q not found in fixture", anchor)
	}
	at := i + len(anchor)
	return doc[:at] + insert + doc[at:]
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func containsSubstr(list []string, sub string) bool {
	for _, s := range list {
		if indexOf(s, sub) >= 0 {
			return true
		}
	}
	return false
}
