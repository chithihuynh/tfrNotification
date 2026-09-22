// Package geo answers one question: does a TFR shape touch the region of interest?
//
// Everything here works in nautical miles, because that is the unit the FAA
// publishes radii in and the unit REGION_BUFFER_NM is expressed in.
//
// Distances use a local equirectangular projection centred on the point being
// measured: one degree of latitude is 60 NM by definition, and one degree of
// longitude is 60*cos(lat) NM. Over the tens of nautical miles a TFR spans, the
// error against a full geodesic is far below the precision of the source data,
// and it lets point-to-segment distance be an ordinary planar projection instead
// of an iterative solve.
package geo

import (
	"math"

	"github.com/paulmach/orb"
	"github.com/paulmach/orb/planar"
)

// NMPerDegreeLat is exact: the nautical mile is defined as one minute of arc.
const NMPerDegreeLat = 60.0

// localFrame projects lon/lat onto a plane in nautical miles about a reference
// point. Valid for the small extents we deal with.
type localFrame struct {
	refLon, refLat float64
	cosLat         float64
}

func frameAt(ref orb.Point) localFrame {
	return localFrame{
		refLon: ref.Lon(),
		refLat: ref.Lat(),
		cosLat: math.Cos(ref.Lat() * math.Pi / 180),
	}
}

// project maps a lon/lat point into nautical-mile x/y about the frame origin.
func (f localFrame) project(p orb.Point) (x, y float64) {
	return (p.Lon() - f.refLon) * NMPerDegreeLat * f.cosLat,
		(p.Lat() - f.refLat) * NMPerDegreeLat
}

// DistanceNM is the great-circle-ish distance between two points, in NM.
func DistanceNM(a, b orb.Point) float64 {
	f := frameAt(a)
	x, y := f.project(b)
	return math.Hypot(x, y)
}

// pointToSegmentNM is the shortest distance in NM from p to the segment ab.
func pointToSegmentNM(p, a, b orb.Point) float64 {
	f := frameAt(p)
	ax, ay := f.project(a)
	bx, by := f.project(b)

	dx, dy := bx-ax, by-ay
	if dx == 0 && dy == 0 {
		return math.Hypot(ax, ay)
	}
	// p is at the origin of the frame, so the projection parameter simplifies.
	t := -(ax*dx + ay*dy) / (dx*dx + dy*dy)
	t = math.Max(0, math.Min(1, t))
	return math.Hypot(ax+t*dx, ay+t*dy)
}

// DistanceToRingNM is the shortest distance in NM from p to a ring's boundary.
// It ignores containment: a point deep inside the ring still returns its
// distance to the nearest edge. Callers that want "0 when inside" must test
// containment separately.
func DistanceToRingNM(p orb.Point, ring orb.Ring) float64 {
	if len(ring) < 2 {
		if len(ring) == 1 {
			return DistanceNM(p, ring[0])
		}
		return math.Inf(1)
	}
	best := math.Inf(1)
	for i := 0; i+1 < len(ring); i++ {
		if d := pointToSegmentNM(p, ring[i], ring[i+1]); d < best {
			best = d
		}
	}
	return best
}

// ringContains and polygonContains wrap orb's planar predicates. Point-in-polygon
// by ray casting is topologically exact in lon/lat space for regions that do not
// cross the antimeridian or a pole, which covers everything we care about. They
// are centralised here so there is a single place to adapt if orb's API moves.
func ringContains(r orb.Ring, p orb.Point) bool {
	return planar.RingContains(r, p)
}

func polygonContains(poly orb.Polygon, p orb.Point) bool {
	return planar.PolygonContains(poly, p)
}

// DistanceToPolygonNM is the distance in NM from p to a polygon: 0 if p is
// inside the outer ring and not inside a hole, otherwise the distance to the
// nearest boundary.
func DistanceToPolygonNM(p orb.Point, poly orb.Polygon) float64 {
	if len(poly) == 0 {
		return math.Inf(1)
	}
	if polygonContains(poly, p) {
		return 0
	}
	best := math.Inf(1)
	for _, ring := range poly {
		if d := DistanceToRingNM(p, ring); d < best {
			best = d
		}
	}
	return best
}

// DistanceToMultiPolygonNM is DistanceToPolygonNM over every member polygon.
func DistanceToMultiPolygonNM(p orb.Point, mp orb.MultiPolygon) float64 {
	best := math.Inf(1)
	for _, poly := range mp {
		if d := DistanceToPolygonNM(p, poly); d < best {
			best = d
			if best == 0 {
				return 0
			}
		}
	}
	return best
}

// segmentsIntersect reports whether segments p1p2 and p3p4 cross, including at
// an endpoint or along a collinear overlap.
//
// This is the one geometry primitive written by hand rather than taken from a
// library: orb provides point-in-polygon and distance helpers but exports no
// segment-intersection or polygon-boolean operation, and pulling in a full
// boolean-ops dependency for a single predicate is not worth it. The standard
// orientation test below is small enough to verify by reading and is covered
// directly by tests.
func segmentsIntersect(p1, p2, p3, p4 orb.Point) bool {
	d1 := orientation(p3, p4, p1)
	d2 := orientation(p3, p4, p2)
	d3 := orientation(p1, p2, p3)
	d4 := orientation(p1, p2, p4)

	if ((d1 > 0 && d2 < 0) || (d1 < 0 && d2 > 0)) &&
		((d3 > 0 && d4 < 0) || (d3 < 0 && d4 > 0)) {
		return true
	}

	// Collinear-and-overlapping cases.
	switch {
	case d1 == 0 && onSegment(p3, p4, p1):
		return true
	case d2 == 0 && onSegment(p3, p4, p2):
		return true
	case d3 == 0 && onSegment(p1, p2, p3):
		return true
	case d4 == 0 && onSegment(p1, p2, p4):
		return true
	}
	return false
}

// orientation returns the sign of the cross product (b-a)x(c-a): positive for a
// counter-clockwise turn, negative for clockwise, zero for collinear.
func orientation(a, b, c orb.Point) float64 {
	v := (b.Lon()-a.Lon())*(c.Lat()-a.Lat()) - (b.Lat()-a.Lat())*(c.Lon()-a.Lon())
	const eps = 1e-12
	if v > eps {
		return 1
	}
	if v < -eps {
		return -1
	}
	return 0
}

// onSegment assumes a, b, c are collinear and reports whether c lies within the
// bounding box of ab.
func onSegment(a, b, c orb.Point) bool {
	return math.Min(a.Lon(), b.Lon()) <= c.Lon() && c.Lon() <= math.Max(a.Lon(), b.Lon()) &&
		math.Min(a.Lat(), b.Lat()) <= c.Lat() && c.Lat() <= math.Max(a.Lat(), b.Lat())
}

// RingsIntersect reports whether two closed rings share any area or boundary:
// an edge crossing, or either ring wholly containing the other.
func RingsIntersect(a, b orb.Ring) bool {
	if len(a) < 2 || len(b) < 2 {
		return false
	}
	for i := 0; i+1 < len(a); i++ {
		for j := 0; j+1 < len(b); j++ {
			if segmentsIntersect(a[i], a[i+1], b[j], b[j+1]) {
				return true
			}
		}
	}
	// No crossing: one may still be entirely inside the other.
	if ringContains(b, a[0]) || ringContains(a, b[0]) {
		return true
	}
	return false
}

// RingDistanceNM is the shortest distance in NM between two disjoint rings. It
// returns 0 when they intersect.
func RingDistanceNM(a, b orb.Ring) float64 {
	if RingsIntersect(a, b) {
		return 0
	}
	best := math.Inf(1)
	for _, p := range a {
		if d := DistanceToRingNM(p, b); d < best {
			best = d
		}
	}
	for _, p := range b {
		if d := DistanceToRingNM(p, a); d < best {
			best = d
		}
	}
	return best
}

// boundsOverlapNM reports whether two bounds come within pad nautical miles of
// each other. It is a cheap reject used before the O(n*m) edge comparison.
func boundsOverlapNM(a, b orb.Bound, padNM float64) bool {
	latPad := padNM / NMPerDegreeLat
	// Use the higher-magnitude latitude so the longitude pad is never too small.
	maxLat := math.Max(math.Abs(a.Max.Lat()), math.Abs(b.Max.Lat()))
	cosLat := math.Max(0.01, math.Cos(maxLat*math.Pi/180))
	lonPad := padNM / (NMPerDegreeLat * cosLat)

	return a.Min.Lon()-lonPad <= b.Max.Lon() && b.Min.Lon()-lonPad <= a.Max.Lon() &&
		a.Min.Lat()-latPad <= b.Max.Lat() && b.Min.Lat()-latPad <= a.Max.Lat()
}
