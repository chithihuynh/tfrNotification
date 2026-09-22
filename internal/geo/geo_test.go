package geo

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/paulmach/orb"

	"github.com/chithihuynh/tfrNotification/internal/faa"
)

// regionPath points at the shipped Front Range polygon so the tests exercise
// the real configuration rather than a stand-in.
func regionPath() string {
	return filepath.Join("..", "..", "configs", "front_range.geojson")
}

func loadFrontRange(t *testing.T, bufferNM float64) *Region {
	t.Helper()
	r, err := LoadRegion(regionPath(), bufferNM)
	if err != nil {
		t.Fatalf("LoadRegion: %v", err)
	}
	return r
}

func circle(lat, lon, radiusNM float64) faa.Shape {
	return faa.Shape{Kind: faa.ShapeCircle, Center: orb.Point{lon, lat}, RadiusNM: radiusNM}
}

func box(minLat, minLon, maxLat, maxLon float64) faa.Shape {
	return faa.Shape{Kind: faa.ShapePolygon, Ring: orb.Ring{
		{minLon, minLat}, {maxLon, minLat}, {maxLon, maxLat}, {minLon, maxLat}, {minLon, minLat},
	}}
}

func TestLoadRegion(t *testing.T) {
	r := loadFrontRange(t, 0)
	if len(r.Polygons) != 1 {
		t.Fatalf("got %d polygons, want 1", len(r.Polygons))
	}
	if r.Name() != "Colorado Front Range" {
		t.Errorf("Name = %q", r.Name())
	}

	// Sanity-check the shipped polygon against well-known places.
	inside := []struct {
		name     string
		lat, lon float64
	}{
		{"Fort Collins", 40.585, -105.084},
		{"Boulder", 40.009, -105.267},
		{"Denver", 39.739, -104.990},
		{"Colorado Springs", 38.834, -104.821},
		{"Pueblo", 38.254, -104.609},
	}
	for _, p := range inside {
		if !r.ContainsPoint(orb.Point{p.lon, p.lat}) {
			t.Errorf("%s should be inside the Front Range region", p.name)
		}
	}

	outside := []struct {
		name     string
		lat, lon float64
	}{
		{"Grand Junction", 39.064, -108.551},
		{"Cheyenne WY", 41.140, -104.820},
		{"Alamosa", 37.468, -105.870},
		{"Goodland KS", 39.350, -101.710},
	}
	for _, p := range outside {
		if r.ContainsPoint(orb.Point{p.lon, p.lat}) {
			t.Errorf("%s should be outside the Front Range region", p.name)
		}
	}
}

func TestRegionBadInput(t *testing.T) {
	if _, err := ParseRegion([]byte("not geojson"), 0); err == nil {
		t.Error("want an error for non-GeoJSON input")
	}
	// A geometry with no polygons is useless as a region.
	pointOnly := `{"type":"FeatureCollection","features":[
		{"type":"Feature","properties":{},"geometry":{"type":"Point","coordinates":[-105,40]}}]}`
	if _, err := ParseRegion([]byte(pointOnly), 0); err == nil {
		t.Error("want an error when the file contains no Polygon geometry")
	}
	if _, err := ParseRegion([]byte("{}"), -1); err == nil {
		t.Error("want an error for a negative buffer")
	}
}

func TestOverlapFullyInside(t *testing.T) {
	r := loadFrontRange(t, 0)
	// A small circle over Denver.
	if !r.Overlaps(circle(39.739, -104.990, 3)) {
		t.Error("a circle entirely inside the region must overlap it")
	}
}

func TestOverlapFullyOutsideFar(t *testing.T) {
	r := loadFrontRange(t, 0)
	if r.Overlaps(circle(39.064, -108.551, 5)) {
		t.Error("a Grand Junction circle must not overlap the Front Range")
	}
	if r.Overlaps(circle(28.5, -81.4, 3)) {
		t.Error("an Orlando circle must not overlap the Front Range")
	}
}

// The case the prompt calls out explicitly: a circle whose CENTRE is outside the
// region but whose RADIUS reaches inside. A centre-point-in-polygon check would
// wrongly exclude this.
func TestOverlapCircleCenterOutsideRadiusReachesIn(t *testing.T) {
	r := loadFrontRange(t, 0)

	// The region's northern edge is at 40.75N. Put the centre 6 NM north of it
	// (0.1 degrees) and give it a 10 NM radius.
	const centerLat = 40.85
	const centerLon = -105.00

	if r.ContainsPoint(orb.Point{centerLon, centerLat}) {
		t.Fatal("test setup is wrong: the centre should be outside the region")
	}

	d := r.DistanceNM(orb.Point{centerLon, centerLat})
	if d < 5 || d > 7 {
		t.Fatalf("test setup is wrong: centre is %.2f NM from the region, want about 6", d)
	}

	if !r.Overlaps(circle(centerLat, centerLon, 10)) {
		t.Error("a circle centred outside whose radius reaches inside MUST be included")
	}
	// The same centre with a radius too short to reach must be excluded.
	if r.Overlaps(circle(centerLat, centerLon, 3)) {
		t.Error("a circle centred outside whose radius does not reach must be excluded")
	}
}

// Fully outside but close: excluded at buffer 0, included at buffer 5.
func TestOverlapBuffer(t *testing.T) {
	// Centre 3 NM north of the 40.75N edge with a 1 NM radius leaves a 2 NM gap.
	const lat = 40.80 // 0.05 degrees == 3 NM north of the edge
	const lon = -105.00
	shape := circle(lat, lon, 1)

	strict := loadFrontRange(t, 0)
	if strict.Overlaps(shape) {
		t.Error("a circle 2 NM clear of the edge must be excluded with REGION_BUFFER_NM=0")
	}

	buffered := loadFrontRange(t, 5)
	if !buffered.Overlaps(shape) {
		t.Error("the same circle must be included with REGION_BUFFER_NM=5")
	}

	// A 1 NM buffer is still not enough to bridge a 2 NM gap.
	tight := loadFrontRange(t, 1)
	if tight.Overlaps(shape) {
		t.Error("a 1 NM buffer must not bridge a 2 NM gap")
	}
}

// The Wyoming bleed-through case: filed in WY, reaches into northern Colorado.
func TestOverlapWyomingBleedThrough(t *testing.T) {
	r := loadFrontRange(t, 0)

	// Cheyenne is about 23 NM north of the region's northern edge.
	cheyenne := orb.Point{-104.82, 41.14}
	if r.ContainsPoint(cheyenne) {
		t.Fatal("test setup is wrong: Cheyenne should be outside the region")
	}
	d := r.DistanceNM(cheyenne)
	if d < 18 || d > 30 {
		t.Fatalf("Cheyenne is %.1f NM from the region, expected roughly 23", d)
	}

	// A 40 NM fire TFR centred on Cheyenne reaches across the state line.
	if !r.Overlaps(circle(41.14, -104.82, 40)) {
		t.Error("a 40 NM circle over Cheyenne must reach into the Front Range")
	}
	// A 10 NM one does not.
	if r.Overlaps(circle(41.14, -104.82, 10)) {
		t.Error("a 10 NM circle over Cheyenne must not reach the Front Range")
	}
}

// A polygon crossing the region boundary must be included even though much of
// it lies outside.
func TestOverlapPolygonCrossingBoundary(t *testing.T) {
	r := loadFrontRange(t, 0)

	// Runs from inside the region eastward past its edge.
	crossing := box(39.00, -104.70, 39.20, -104.20)
	if !r.Overlaps(crossing) {
		t.Error("a polygon crossing the region boundary must be included")
	}

	// Entirely east of the region.
	clearOutside := box(39.00, -103.50, 39.20, -103.00)
	if r.Overlaps(clearOutside) {
		t.Error("a polygon entirely outside the region must be excluded")
	}

	// Entirely inside.
	wellInside := box(39.60, -105.05, 39.80, -104.85)
	if !r.Overlaps(wellInside) {
		t.Error("a polygon entirely inside the region must be included")
	}
}

// A polygon that swallows the whole region has no edge crossing at all, so the
// containment half of the test is what catches it.
func TestOverlapPolygonContainingRegion(t *testing.T) {
	r := loadFrontRange(t, 0)
	huge := box(30.0, -115.0, 50.0, -95.0)
	if !r.Overlaps(huge) {
		t.Error("a polygon containing the entire region must be included")
	}
}

func TestSegmentsIntersect(t *testing.T) {
	cases := []struct {
		name                   string
		a1, a2, b1, b2         orb.Point
		want                   bool
	}{
		{"crossing X", orb.Point{0, 0}, orb.Point{2, 2}, orb.Point{0, 2}, orb.Point{2, 0}, true},
		{"parallel apart", orb.Point{0, 0}, orb.Point{2, 0}, orb.Point{0, 1}, orb.Point{2, 1}, false},
		{"touching endpoint", orb.Point{0, 0}, orb.Point{1, 1}, orb.Point{1, 1}, orb.Point{2, 0}, true},
		{"T junction", orb.Point{0, 0}, orb.Point{2, 0}, orb.Point{1, 0}, orb.Point{1, 1}, true},
		{"collinear overlap", orb.Point{0, 0}, orb.Point{2, 0}, orb.Point{1, 0}, orb.Point{3, 0}, true},
		{"collinear disjoint", orb.Point{0, 0}, orb.Point{1, 0}, orb.Point{2, 0}, orb.Point{3, 0}, false},
		{"disjoint far", orb.Point{0, 0}, orb.Point{1, 1}, orb.Point{5, 5}, orb.Point{6, 6}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := segmentsIntersect(tc.a1, tc.a2, tc.b1, tc.b2); got != tc.want {
				t.Errorf("segmentsIntersect = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDistanceNM(t *testing.T) {
	// One degree of latitude is 60 NM by definition.
	d := DistanceNM(orb.Point{-105, 40}, orb.Point{-105, 41})
	if math.Abs(d-60) > 0.5 {
		t.Errorf("one degree of latitude = %.3f NM, want 60", d)
	}

	// One degree of longitude at 40N is 60*cos(40) which is about 45.96 NM.
	d = DistanceNM(orb.Point{-105, 40}, orb.Point{-104, 40})
	want := 60 * math.Cos(40*math.Pi/180)
	if math.Abs(d-want) > 0.5 {
		t.Errorf("one degree of longitude at 40N = %.3f NM, want about %.3f", d, want)
	}

	if d := DistanceNM(orb.Point{-105, 40}, orb.Point{-105, 40}); d != 0 {
		t.Errorf("distance to self = %v, want 0", d)
	}
}

func TestDistanceToPolygon(t *testing.T) {
	r := loadFrontRange(t, 0)

	// A point inside is at distance 0.
	if d := r.DistanceNM(orb.Point{-104.99, 39.739}); d != 0 {
		t.Errorf("distance from inside = %v, want 0", d)
	}

	// A point 0.1 degrees north of the 40.75 edge is about 6 NM out.
	d := r.DistanceNM(orb.Point{-105.00, 40.85})
	if math.Abs(d-6) > 0.6 {
		t.Errorf("distance = %.2f NM, want about 6", d)
	}
}

func TestClosestApproachNM(t *testing.T) {
	r := loadFrontRange(t, 0)

	// Overlapping shapes report 0.
	if got := r.ClosestApproachNM([]faa.Shape{circle(39.739, -104.99, 3)}); got != 0 {
		t.Errorf("closest approach for an overlapping shape = %v, want 0", got)
	}

	// A 1 NM circle whose centre is 3 NM out comes within about 2 NM.
	got := r.ClosestApproachNM([]faa.Shape{circle(40.80, -105.00, 1)})
	if math.Abs(got-2) > 0.6 {
		t.Errorf("closest approach = %.2f NM, want about 2", got)
	}
}

func TestOverlapsAnyAndTFR(t *testing.T) {
	r := loadFrontRange(t, 0)

	far := circle(28.5, -81.4, 3)
	near := circle(39.739, -104.99, 3)

	if r.OverlapsAny([]faa.Shape{far}) {
		t.Error("OverlapsAny with only a distant shape should be false")
	}
	if !r.OverlapsAny([]faa.Shape{far, near}) {
		t.Error("OverlapsAny should be true when any shape overlaps")
	}
	if r.OverlapsTFR(nil) {
		t.Error("OverlapsTFR(nil) should be false")
	}

	tfr := &faa.TFR{Areas: []faa.Area{{Shapes: []faa.Shape{far}}, {Shapes: []faa.Shape{near}}}}
	if !r.OverlapsTFR(tfr) {
		t.Error("a TFR with one overlapping area must overlap")
	}
}

// A region with a hole: a shape sitting entirely within the hole is outside the
// region even though it is within the outer ring.
func TestRegionWithHole(t *testing.T) {
	donut := `{"type":"Feature","properties":{"name":"donut"},"geometry":{
		"type":"Polygon","coordinates":[
			[[-106,39],[-104,39],[-104,41],[-106,41],[-106,39]],
			[[-105.5,39.5],[-104.5,39.5],[-104.5,40.5],[-105.5,40.5],[-105.5,39.5]]
		]}}`
	r, err := ParseRegion([]byte(donut), 0)
	if err != nil {
		t.Fatalf("ParseRegion: %v", err)
	}

	// Inside the hole.
	if r.ContainsPoint(orb.Point{-105.0, 40.0}) {
		t.Error("a point in the hole must not be inside the region")
	}
	// In the ring between outer and hole.
	if !r.ContainsPoint(orb.Point{-105.9, 39.1}) {
		t.Error("a point between the outer ring and the hole must be inside the region")
	}

	// A small circle wholly inside the hole does not overlap.
	if r.Overlaps(circle(40.0, -105.0, 1)) {
		t.Error("a circle wholly inside the hole must not overlap the region")
	}
	// A big circle in the hole reaching across into the ring does overlap.
	if !r.Overlaps(circle(40.0, -105.0, 40)) {
		t.Error("a circle spanning out of the hole must overlap the region")
	}
}

func TestWithBuffer(t *testing.T) {
	r := loadFrontRange(t, 0)
	b := r.WithBuffer(10)
	if r.BufferNM != 0 {
		t.Error("WithBuffer must not mutate the original region")
	}
	if b.BufferNM != 10 {
		t.Errorf("buffer = %v, want 10", b.BufferNM)
	}
	if len(b.Polygons) != len(r.Polygons) {
		t.Error("WithBuffer should share the geometry")
	}
}

func TestRegionFileExists(t *testing.T) {
	if _, err := os.Stat(regionPath()); err != nil {
		t.Fatalf("the shipped region file is missing: %v", err)
	}
}
