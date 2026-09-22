package geo

import (
	"fmt"
	"math"
	"os"

	"github.com/paulmach/orb"
	"github.com/paulmach/orb/geojson"

	"github.com/chithihuynh/tfrNotification/internal/faa"
)

// Region is the area of interest a TFR must touch to be worth notifying about.
type Region struct {
	// Polygons is the region as one or more polygons in lon/lat.
	Polygons orb.MultiPolygon
	// BufferNM expands the region: a shape within this many nautical miles of
	// the region counts as overlapping. Zero means strict touching only.
	BufferNM float64

	bound orb.Bound
	name  string
}

// LoadRegion reads a GeoJSON file and returns the region it describes. The file
// may be a FeatureCollection, a single Feature, or a bare geometry; Polygon and
// MultiPolygon geometries are collected and everything else is ignored.
func LoadRegion(path string, bufferNM float64) (*Region, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read region file %s: %w", path, err)
	}
	return ParseRegion(data, bufferNM)
}

// ParseRegion is LoadRegion for already-read bytes.
func ParseRegion(data []byte, bufferNM float64) (*Region, error) {
	if bufferNM < 0 {
		return nil, fmt.Errorf("region buffer must be >= 0, got %v", bufferNM)
	}

	r := &Region{BufferNM: bufferNM}

	if fc, err := geojson.UnmarshalFeatureCollection(data); err == nil && len(fc.Features) > 0 {
		for _, f := range fc.Features {
			r.collect(f.Geometry)
			if r.name == "" {
				if n, ok := f.Properties["name"].(string); ok {
					r.name = n
				}
			}
		}
	} else if f, err := geojson.UnmarshalFeature(data); err == nil && f.Geometry != nil {
		r.collect(f.Geometry)
		if n, ok := f.Properties["name"].(string); ok {
			r.name = n
		}
	} else if g, err := geojson.UnmarshalGeometry(data); err == nil && g.Geometry() != nil {
		r.collect(g.Geometry())
	} else {
		return nil, fmt.Errorf("region file is not a GeoJSON FeatureCollection, Feature or geometry")
	}

	if len(r.Polygons) == 0 {
		return nil, fmt.Errorf("region file contains no Polygon or MultiPolygon geometry")
	}
	if r.name == "" {
		r.name = "region"
	}

	r.bound = r.Polygons[0].Bound()
	for _, p := range r.Polygons[1:] {
		r.bound = r.bound.Union(p.Bound())
	}
	return r, nil
}

func (r *Region) collect(g orb.Geometry) {
	switch v := g.(type) {
	case orb.Polygon:
		r.Polygons = append(r.Polygons, v)
	case orb.MultiPolygon:
		r.Polygons = append(r.Polygons, v...)
	case orb.Collection:
		for _, sub := range v {
			r.collect(sub)
		}
	}
}

// Name is the region's display name, from the GeoJSON "name" property.
func (r *Region) Name() string { return r.name }

// Bound is the region's bounding box, unbuffered.
func (r *Region) Bound() orb.Bound { return r.bound }

// WithBuffer returns a copy of the region using a different buffer. The geometry
// is shared, so this is cheap.
func (r *Region) WithBuffer(bufferNM float64) *Region {
	c := *r
	c.BufferNM = bufferNM
	return &c
}

// ContainsPoint reports whether a point lies inside the region, ignoring the buffer.
func (r *Region) ContainsPoint(p orb.Point) bool {
	for _, poly := range r.Polygons {
		if polygonContains(poly, p) {
			return true
		}
	}
	return false
}

// DistanceNM is the distance from a point to the region, 0 if inside.
func (r *Region) DistanceNM(p orb.Point) float64 {
	return DistanceToMultiPolygonNM(p, r.Polygons)
}

// Overlaps reports whether any part of the shape touches the region, after the
// buffer is applied.
//
// Circles are tested by distance, never by their centre point: a circle whose
// centre is outside the region but whose radius reaches into it overlaps. That
// is the whole reason Shape keeps circles as centre+radius.
func (r *Region) Overlaps(s faa.Shape) bool {
	switch s.Kind {
	case faa.ShapeCircle:
		return r.DistanceNM(s.Center) <= s.RadiusNM+r.BufferNM
	case faa.ShapePolygon:
		return r.overlapsRing(s.Ring)
	default:
		return false
	}
}

func (r *Region) overlapsRing(ring orb.Ring) bool {
	if len(ring) < 3 {
		return false
	}
	if !boundsOverlapNM(ring.Bound(), r.bound, r.BufferNM) {
		return false
	}
	for _, poly := range r.Polygons {
		if len(poly) == 0 {
			continue
		}
		outer := poly[0]
		if RingsIntersect(ring, outer) {
			// A crossing of the outer ring is a real overlap unless the shape
			// sits entirely within a hole.
			if !insideAnyHole(poly, ring) {
				return true
			}
			continue
		}
		if r.BufferNM > 0 && RingDistanceNM(ring, outer) <= r.BufferNM {
			return true
		}
	}
	return false
}

// insideAnyHole reports whether a ring lies wholly inside one of a polygon's holes.
func insideAnyHole(poly orb.Polygon, ring orb.Ring) bool {
	for _, hole := range poly[1:] {
		allIn := true
		for _, p := range ring {
			if !ringContains(hole, p) {
				allIn = false
				break
			}
		}
		if allIn && !RingsIntersect(ring, hole) {
			return true
		}
	}
	return false
}

// OverlapsAny reports whether any of the shapes touches the region.
func (r *Region) OverlapsAny(shapes []faa.Shape) bool {
	for _, s := range shapes {
		if r.Overlaps(s) {
			return true
		}
	}
	return false
}

// OverlapsTFR reports whether any shape of any area of the TFR touches the region.
func (r *Region) OverlapsTFR(t *faa.TFR) bool {
	if t == nil {
		return false
	}
	return r.OverlapsAny(t.AllShapes())
}

// ClosestApproachNM reports the smallest distance in NM from any of the shapes
// to the region, 0 when something overlaps. Useful for logging near-misses.
func (r *Region) ClosestApproachNM(shapes []faa.Shape) float64 {
	best := math.Inf(1)
	for _, s := range shapes {
		var d float64
		switch s.Kind {
		case faa.ShapeCircle:
			d = math.Max(0, r.DistanceNM(s.Center)-s.RadiusNM)
		case faa.ShapePolygon:
			d = math.Inf(1)
			for _, poly := range r.Polygons {
				if len(poly) == 0 {
					continue
				}
				if x := RingDistanceNM(s.Ring, poly[0]); x < d {
					d = x
				}
			}
		default:
			continue
		}
		if d < best {
			best = d
		}
	}
	return best
}
