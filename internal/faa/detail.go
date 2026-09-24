package faa

import (
	"encoding/xml"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/paulmach/orb"
	"github.com/paulmach/orb/geo"
)

// The structs below mirror the real detail_<id>.xml documents served from
// https://tfr.faa.gov/download/. The format is a trimmed AIXM 4.5 dialect the
// FAA calls XNOTAM-Update. Shape of a live document:
//
//	XNOTAM-Update
//	  Group
//	    Add | Replace | Modify           (one per NOTAM; Add in practice)
//	      Not
//	        NotUid          txtNameAcctFac, noSeqNo, dateIssued
//	        dateEffective / dateExpire   UTC, no zone suffix
//	        AffLocGroup     txtNameCity, txtNameUSState
//	        codeFacility    ARTCC, e.g. ZDV
//	        TfrNot
//	          codeType      the CFR cite, e.g. 91.137(a)(1)
//	          TFRAreaGroup  (repeated)
//	            aseTFRArea      vertical limits + schedule
//	            aseShapes/Abd   PRIMITIVE geometry (Avx: CIR / GRC / CWA / CCA)
//	            abdMergedArea   FAA's own densified boundary of the merged area
//
// We prefer aseShapes because it keeps circles as centre+radius. abdMergedArea
// is only a fallback: it is already densified, so a circle arrives as a ~36-gon
// and the radius-based overlap test would degrade to a polygon test.

type xDoc struct {
	XMLName xml.Name `xml:"XNOTAM-Update"`
	Groups  []xGroup `xml:"Group"`
}

type xGroup struct {
	Add     []xNotWrap `xml:"Add"`
	Replace []xNotWrap `xml:"Replace"`
	Modify  []xNotWrap `xml:"Modify"`
}

type xNotWrap struct {
	Not []xNot `xml:"Not"`
}

type xNot struct {
	NotUid        xNotUid `xml:"NotUid"`
	DateEffective string  `xml:"dateEffective"`
	DateExpire    string  `xml:"dateExpire"`
	CodeTimeZone  string  `xml:"codeTimeZone"`
	AffLocGroup   xAffLoc `xml:"AffLocGroup"`
	CodeFacility  string  `xml:"codeFacility"`
	TfrNot        xTfrNot `xml:"TfrNot"`
	TxtDescrUSNS  string  `xml:"txtDescrUSNS"`
}

type xNotUid struct {
	TxtNameAcctFac string `xml:"txtNameAcctFac"`
	DateIndexYear  string `xml:"dateIndexYear"`
	NoSeqNo        string `xml:"noSeqNo"`
	DateIssued     string `xml:"dateIssued"`
	TxtLocalName   string `xml:"txtLocalName"`
}

type xAffLoc struct {
	TxtNameCity    string `xml:"txtNameCity"`
	TxtNameUSState string `xml:"txtNameUSState"`
}

type xTfrNot struct {
	CodeType     string          `xml:"codeType"`
	TFRAreaGroup []xTFRAreaGroup `xml:"TFRAreaGroup"`
}

type xTFRAreaGroup struct {
	AseTFRArea    xAseTFRArea `xml:"aseTFRArea"`
	AseShapes     []xAseShape `xml:"aseShapes"`
	AbdMergedArea *xAbd       `xml:"abdMergedArea"`
}

type xAseTFRArea struct {
	TxtName string `xml:"txtName"`

	CodeDistVerUpper string `xml:"codeDistVerUpper"`
	ValDistVerUpper  string `xml:"valDistVerUpper"`
	UomDistVerUpper  string `xml:"uomDistVerUpper"`

	CodeDistVerLower string `xml:"codeDistVerLower"`
	ValDistVerLower  string `xml:"valDistVerLower"`
	UomDistVerLower  string `xml:"uomDistVerLower"`

	ScheduleGroup []xSchedule `xml:"ScheduleGroup"`
}

type xSchedule struct {
	DateEffective string `xml:"dateEffective"`
	DateExpire    string `xml:"dateExpire"`
}

type xAseShape struct {
	Abd []xAbd `xml:"Abd"`
}

type xAbd struct {
	TxtRmk string `xml:"txtRmk"`
	Avx    []xAvx `xml:"Avx"`
}

// xAvx is one element of a boundary definition:
//
//	GRC       great-circle leg to this vertex
//	RHL       rhumb line leg (treated as GRC; the difference is negligible here)
//	CIR       the whole boundary is a circle centred on this point
//	CWA / CCA clockwise / counter-clockwise arc about geoLatArc,geoLongArc
//
// An arc element usually has NO geoLat/geoLong of its own — it joins the vertex
// before it to the vertex after it. See shapesFromAvx, which handles both that
// form and the rarer one where the arc also carries a vertex.
type xAvx struct {
	CodeType     string `xml:"codeType"`
	CodeDatum    string `xml:"codeDatum"`
	GeoLat       string `xml:"geoLat"`
	GeoLong      string `xml:"geoLong"`
	GeoLatArc    string `xml:"geoLatArc"`
	GeoLongArc   string `xml:"geoLongArc"`
	ValRadiusArc string `xml:"valRadiusArc"`
	UomRadiusArc string `xml:"uomRadiusArc"`
}

// arcSegmentDegrees is how finely CWA/CCA arcs are densified into vertices.
// 5 degrees keeps the chord error under ~0.1% of the radius, well below the
// precision of the source data.
const arcSegmentDegrees = 5.0

// ParseDetail turns a detail_<id>.xml document into a TFR. The list entry
// supplies the category and description, which the XML does not carry in a
// readable form; pass the zero ListEntry if you only have the XML.
func ParseDetail(data []byte, entry ListEntry) (*TFR, error) {
	var doc xDoc
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse detail xml: %w", err)
	}

	not, err := firstNot(doc)
	if err != nil {
		return nil, err
	}

	notamID := entry.NotamID
	if notamID == "" {
		notamID = reconstructNotamID(not)
	}

	t := &TFR{
		NotamID:       notamID,
		Facility:      firstNonEmpty(not.CodeFacility, entry.Facility),
		Type:          entry.Type,
		CFR:           strings.TrimSpace(not.TfrNot.CodeType),
		City:          titleCase(not.AffLocGroup.TxtNameCity),
		State:         stateAbbrev(not.AffLocGroup.TxtNameUSState, entry.State),
		Description:   entry.Description,
		DetailPageURL: DetailPageURL(notamID),
	}

	if v, ok := parseXNotamTime(not.NotUid.DateIssued); ok {
		t.Issued = v
	}
	if v, ok := parseXNotamTime(not.DateEffective); ok {
		t.Start = v
	}
	// A missing, empty or unparseable dateExpire means "until further notice".
	// It must stay nil rather than becoming the zero time, or every consumer
	// downstream would read the TFR as having ended in year 1.
	if v, ok := parseXNotamTime(not.DateExpire); ok {
		t.End = &v
	}

	for i, g := range not.TfrNot.TFRAreaGroup {
		area, err := parseArea(g, i)
		if err != nil {
			return nil, fmt.Errorf("notam %s area %d: %w", notamID, i, err)
		}
		t.Areas = append(t.Areas, area)
	}

	if len(t.Areas) == 0 {
		return nil, fmt.Errorf("notam %s: detail xml contains no TFR areas", notamID)
	}
	if t.Start.IsZero() {
		// Fall back to the earliest area schedule before giving up.
		for _, a := range t.Areas {
			if !a.Start.IsZero() && (t.Start.IsZero() || a.Start.Before(t.Start)) {
				t.Start = a.Start
			}
		}
	}
	if t.Start.IsZero() {
		return nil, fmt.Errorf("notam %s: no effective time found", notamID)
	}

	return t, nil
}

func firstNot(doc xDoc) (xNot, error) {
	for _, g := range doc.Groups {
		for _, wraps := range [][]xNotWrap{g.Add, g.Replace, g.Modify} {
			for _, w := range wraps {
				if len(w.Not) > 0 {
					return w.Not[0], nil
				}
			}
		}
	}
	return xNot{}, fmt.Errorf("detail xml contains no <Not> element under Add/Replace/Modify")
}

func parseArea(g xTFRAreaGroup, idx int) (Area, error) {
	a := Area{Name: strings.TrimSpace(g.AseTFRArea.TxtName)}
	if a.Name == "" {
		a.Name = fmt.Sprintf("Area %d", idx+1)
	}

	a.Lower = parseAltitude(g.AseTFRArea.CodeDistVerLower, g.AseTFRArea.ValDistVerLower, g.AseTFRArea.UomDistVerLower, false)
	a.Upper = parseAltitude(g.AseTFRArea.CodeDistVerUpper, g.AseTFRArea.ValDistVerUpper, g.AseTFRArea.UomDistVerUpper, true)

	for _, s := range g.AseTFRArea.ScheduleGroup {
		if v, ok := parseXNotamTime(s.DateEffective); ok && (a.Start.IsZero() || v.Before(a.Start)) {
			a.Start = v
		}
		if v, ok := parseXNotamTime(s.DateExpire); ok && (a.End == nil || v.After(*a.End)) {
			vv := v
			a.End = &vv
		}
	}

	// Primitive shapes first.
	for _, shp := range g.AseShapes {
		for _, abd := range shp.Abd {
			shapes, err := shapesFromAvx(abd.Avx)
			if err != nil {
				return a, err
			}
			a.Shapes = append(a.Shapes, shapes...)
		}
	}

	// Only fall back to the merged (already densified) boundary if no primitives
	// were present.
	if len(a.Shapes) == 0 && g.AbdMergedArea != nil {
		shapes, err := shapesFromAvx(g.AbdMergedArea.Avx)
		if err != nil {
			return a, err
		}
		a.Shapes = append(a.Shapes, shapes...)
	}

	if len(a.Shapes) == 0 {
		return a, fmt.Errorf("no usable geometry in area %q", a.Name)
	}
	return a, nil
}

// shapesFromAvx walks a boundary vertex list and produces shapes. A CIR vertex
// yields a standalone circle; everything else accumulates into a ring, with
// CWA/CCA arcs densified in place.
//
// Not every Avx carries a vertex. Live documents express an arc as an element
// holding ONLY the arc centre and radius, sitting between the two vertices it
// joins — see detail_6_5408_arc.xml, a real sector-shaped TFR:
//
//	Avx GRC  A            \
//	Avx GRC  B             |  straight leg A->B
//	Avx CWA  centre only   |  arc from B, about this centre, round to...
//	Avx GRC  A            /   ...here, closing the ring
//
// Other documents put a vertex on the arc element itself, so both forms are
// handled: if the element has its own geoLat/geoLong the arc starts there,
// otherwise it starts from the previous point already in the ring.
func shapesFromAvx(avx []xAvx) ([]Shape, error) {
	var (
		out  []Shape
		ring orb.Ring
	)

	flush := func() {
		if len(ring) >= 3 {
			r := ring.Clone()
			if r[0] != r[len(r)-1] {
				r = append(r, r[0])
			}
			out = append(out, Shape{Kind: ShapePolygon, Ring: r})
		}
		ring = nil
	}

	for i, v := range avx {
		codeType := strings.ToUpper(strings.TrimSpace(v.CodeType))

		switch codeType {
		case "CIR":
			pt, err := avxPoint(v)
			if err != nil {
				return nil, err
			}
			radius, err := radiusNM(v.ValRadiusArc, v.UomRadiusArc)
			if err != nil {
				return nil, fmt.Errorf("circle radius: %w", err)
			}
			flush()
			out = append(out, Shape{Kind: ShapeCircle, Center: pt, RadiusNM: radius})

		case "CWA", "CCA":
			center, err := arcCenter(v)
			if err != nil {
				return nil, err
			}

			// Where the arc starts: its own vertex if it has one, otherwise
			// wherever the ring currently ends.
			var from orb.Point
			switch {
			case hasPoint(v):
				p, err := avxPoint(v)
				if err != nil {
					return nil, err
				}
				from = p
				ring = append(ring, p)
			case len(ring) > 0:
				from = ring[len(ring)-1]
			default:
				// No vertex of its own and nothing before it: no start point,
				// so there is no arc to draw.
				continue
			}

			// Where it ends: the next element that carries a vertex, or back
			// round to the start of the ring if this arc closes it.
			to, ok := nextPoint(avx, i)
			if !ok {
				if len(ring) == 0 {
					continue
				}
				to = ring[0]
			}

			// densifyArc returns only the intermediate points; the endpoint is
			// appended by the next iteration (or by flush, when closing).
			ring = append(ring, densifyArc(center, from, to, codeType == "CWA")...)

		default: // GRC, RHL, and anything unrecognised: a plain vertex.
			pt, err := avxPoint(v)
			if err != nil {
				return nil, err
			}
			ring = append(ring, pt)
		}
	}
	flush()

	if len(out) == 0 {
		return nil, fmt.Errorf("boundary had %d vertices but produced no shape", len(avx))
	}
	return out, nil
}

// hasPoint reports whether an Avx carries its own boundary vertex, as opposed
// to only an arc centre.
func hasPoint(v xAvx) bool {
	return strings.TrimSpace(v.GeoLat) != "" && strings.TrimSpace(v.GeoLong) != ""
}

// nextPoint returns the next vertex after index i that actually carries one,
// skipping arc elements that only define a centre.
func nextPoint(avx []xAvx, i int) (orb.Point, bool) {
	for j := i + 1; j < len(avx); j++ {
		if !hasPoint(avx[j]) {
			continue
		}
		if p, err := avxPoint(avx[j]); err == nil {
			return p, true
		}
	}
	return orb.Point{}, false
}

func avxPoint(v xAvx) (orb.Point, error) {
	lat, err := ParseCoord(v.GeoLat)
	if err != nil {
		return orb.Point{}, fmt.Errorf("geoLat: %w", err)
	}
	lon, err := ParseCoord(v.GeoLong)
	if err != nil {
		return orb.Point{}, fmt.Errorf("geoLong: %w", err)
	}
	return orb.Point{lon, lat}, nil
}

func arcCenter(v xAvx) (orb.Point, error) {
	if strings.TrimSpace(v.GeoLatArc) == "" || strings.TrimSpace(v.GeoLongArc) == "" {
		return orb.Point{}, fmt.Errorf("arc vertex is missing geoLatArc/geoLongArc")
	}
	lat, err := ParseCoord(v.GeoLatArc)
	if err != nil {
		return orb.Point{}, fmt.Errorf("geoLatArc: %w", err)
	}
	lon, err := ParseCoord(v.GeoLongArc)
	if err != nil {
		return orb.Point{}, fmt.Errorf("geoLongArc: %w", err)
	}
	return orb.Point{lon, lat}, nil
}

// densifyArc returns the intermediate vertices of the arc from `from` to `to`
// about `center`, exclusive of both endpoints.
func densifyArc(center, from, to orb.Point, clockwise bool) orb.Ring {
	startBrg := geo.Bearing(center, from)
	endBrg := geo.Bearing(center, to)
	radius := geo.Distance(center, from) // metres

	sweep := endBrg - startBrg
	if clockwise {
		for sweep <= 0 {
			sweep += 360
		}
	} else {
		for sweep >= 0 {
			sweep -= 360
		}
	}

	steps := int(math.Abs(sweep) / arcSegmentDegrees)
	if steps < 1 {
		return nil
	}

	out := make(orb.Ring, 0, steps)
	for i := 1; i < steps; i++ {
		brg := startBrg + sweep*float64(i)/float64(steps)
		out = append(out, geo.PointAtBearingAndDistance(center, brg, radius))
	}
	return out
}

func radiusNM(val, uom string) (float64, error) {
	v, err := strconv.ParseFloat(strings.TrimSpace(val), 64)
	if err != nil {
		return 0, fmt.Errorf("value %q: %w", val, err)
	}
	if v <= 0 {
		return 0, fmt.Errorf("non-positive radius %v", v)
	}
	switch strings.ToUpper(strings.TrimSpace(uom)) {
	case "", "NM":
		return v, nil
	case "KM":
		return v / 1.852, nil
	case "M":
		return v / 1852, nil
	case "MI", "SM":
		return v * 0.868976, nil
	case "FT":
		return v / 6076.12, nil
	default:
		return 0, fmt.Errorf("unrecognised radius unit %q", uom)
	}
}

// parseAltitude maps the AIXM codeDistVer* triple onto our Altitude.
//
//	HEI -> height AGL      ALT -> altitude MSL      STD -> flight level
//
// An upper limit of "UNL" (unlimited) is reported as such rather than as a number.
// isUpper decides the fallback when the value is missing or unparseable: an
// absent ceiling means unlimited, an absent floor means the surface. Getting
// this backwards would render a ground-to-unlimited TFR as a zero-height sliver.
func parseAltitude(code, val, uom string, isUpper bool) Altitude {
	code = strings.ToUpper(strings.TrimSpace(code))
	val = strings.ToUpper(strings.TrimSpace(val))
	uom = strings.ToUpper(strings.TrimSpace(uom))

	if code == "UNL" || val == "UNL" || val == "UNLTD" {
		return Altitude{Unlimited: true, Ref: RefMSL}
	}

	f, err := strconv.ParseFloat(val, 64)
	if err != nil {
		if isUpper {
			return Altitude{Unlimited: true, Ref: RefMSL}
		}
		return Altitude{Value: 0, Ref: RefAGL}
	}

	ref := RefMSL
	switch code {
	case "HEI":
		ref = RefAGL
	case "STD":
		ref = RefFL
	case "ALT":
		ref = RefMSL
	}

	switch uom {
	case "FL":
		ref = RefFL
	case "M":
		f = f * 3.28084 // metres to feet
	}

	return Altitude{Value: int(math.Round(f)), Ref: ref}
}

// parseXNotamTime reads the feed's timestamps. They are UTC but carry no zone
// suffix, e.g. "2026-09-22T19:45:00". Returns ok=false for empty or unparseable
// input, which callers must treat as "not specified", never as the zero time.
func parseXNotamTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	layouts := []string{
		"2006-01-02T15:04:05",
		"2006-01-02T15:04:05Z07:00",
		"2006-01-02T15:04",
		"2006-01-02 15:04:05",
		"2006-01-02",
	}
	for _, l := range layouts {
		if t, err := time.ParseInLocation(l, s, time.UTC); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func reconstructNotamID(not xNot) string {
	seq := strings.TrimSpace(not.NotUid.NoSeqNo)
	year := strings.TrimSpace(not.NotUid.DateIndexYear)
	if seq == "" {
		return ""
	}
	if len(year) == 4 {
		// The FAA renders "2026" + sequence 4614 as "6/4614": the NOTAM series
		// digit is the last digit of the year.
		return year[3:] + "/" + seq
	}
	return seq
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func titleCase(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	// The feed mixes "Middleburg" and "BROWNSVILLE". Normalise the shouty ones.
	if s != strings.ToUpper(s) {
		return s
	}
	words := strings.Fields(strings.ToLower(s))
	for i, w := range words {
		r := []rune(w)
		r[0] = []rune(strings.ToUpper(string(r[0])))[0]
		words[i] = string(r)
	}
	return strings.Join(words, " ")
}

// usStates maps the feed's spelled-out state names to postal abbreviations.
var usStates = map[string]string{
	"ALABAMA": "AL", "ALASKA": "AK", "ARIZONA": "AZ", "ARKANSAS": "AR",
	"CALIFORNIA": "CA", "COLORADO": "CO", "CONNECTICUT": "CT", "DELAWARE": "DE",
	"DISTRICT OF COLUMBIA": "DC", "FLORIDA": "FL", "GEORGIA": "GA", "HAWAII": "HI",
	"IDAHO": "ID", "ILLINOIS": "IL", "INDIANA": "IN", "IOWA": "IA",
	"KANSAS": "KS", "KENTUCKY": "KY", "LOUISIANA": "LA", "MAINE": "ME",
	"MARYLAND": "MD", "MASSACHUSETTS": "MA", "MICHIGAN": "MI", "MINNESOTA": "MN",
	"MISSISSIPPI": "MS", "MISSOURI": "MO", "MONTANA": "MT", "NEBRASKA": "NE",
	"NEVADA": "NV", "NEW HAMPSHIRE": "NH", "NEW JERSEY": "NJ", "NEW MEXICO": "NM",
	"NEW YORK": "NY", "NORTH CAROLINA": "NC", "NORTH DAKOTA": "ND", "OHIO": "OH",
	"OKLAHOMA": "OK", "OREGON": "OR", "PENNSYLVANIA": "PA", "PUERTO RICO": "PR",
	"RHODE ISLAND": "RI", "SOUTH CAROLINA": "SC", "SOUTH DAKOTA": "SD",
	"TENNESSEE": "TN", "TEXAS": "TX", "UTAH": "UT", "VERMONT": "VT",
	"VIRGINIA": "VA", "WASHINGTON": "WA", "WEST VIRGINIA": "WV",
	"WISCONSIN": "WI", "WYOMING": "WY",
}

// stateAbbrev prefers the XML's spelled-out state, falling back to the list entry.
func stateAbbrev(xmlState, listState string) string {
	if s := strings.ToUpper(strings.TrimSpace(xmlState)); s != "" {
		if abbr, ok := usStates[s]; ok {
			return abbr
		}
		if len(s) == 2 {
			return s
		}
	}
	return strings.ToUpper(strings.TrimSpace(listState))
}
