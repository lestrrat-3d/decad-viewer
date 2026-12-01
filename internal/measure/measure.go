// Package measure computes what the viewer reports about bodies, faces, edges
// and points. A body's area, volume and bounds are decad's own readings of its
// mesh, each with decad's bound. A body's centroid and inertia, a face's area
// and an edge's length are computed here from the mesh, because decad's public
// API has no reading of them for a mesh body; they are exact for the mesh and
// differ from the source solid by the tessellation (see the doc of each
// function). The package never recovers from a panic.
package measure

import (
	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/meshprep"
	"github.com/lestrrat-3d/r3"
	"github.com/lestrrat-3d/units"
)

// Quantity is a reading and the bound decad states on it. Bound is 0 for a
// value computed here, whose error is the tessellation's, which the caller
// reports separately.
type Quantity struct {
	Value, Bound float64
}

// Body is what the viewer reports about a whole body.
type Body struct {
	// Min and Max are the exact bounds of the mesh in mm.
	Min, Max r3.Vec
	// Area is the area of the mesh in mm² with decad's bound.
	Area Quantity
	// Volume is the volume the mesh encloses in mm³ with decad's bound. HasVolume
	// is false for a mesh that is open or wound inside out.
	Volume    Quantity
	HasVolume bool
	// Closed and Shells come from decad's mesh report.
	Closed bool
	Shells int
}

// Measure reads the body's mesh. It returns decad's error for an area that is
// not representable.
func Measure(m *decad.MeshBody) (Body, error) {
	var out Body
	box := m.Bounds()
	out.Min, out.Max = box.Min, box.Max
	rep := m.Report()
	out.Closed, out.Shells = rep.Closed, rep.Shells

	area, err := m.Area()
	if err != nil {
		return out, err
	}
	if out.Area, err = quantity(area, units.SquareMillimeters(1)); err != nil {
		return out, err
	}
	vol, err := m.Volume()
	if err != nil {
		return out, nil //nolint:nilerr // an open mesh has no volume; that is a reading, not a fault
	}
	if out.Volume, err = quantity(vol, units.CubicMillimeters(1)); err != nil {
		return out, err
	}
	out.HasVolume = true
	return out, nil
}

func quantity(m decad.Measurement, unit units.Value) (Quantity, error) {
	v, err := m.Value.In(unit.Unit())
	if err != nil {
		return Quantity{}, err
	}
	b, err := m.Bound.In(unit.Unit())
	if err != nil {
		return Quantity{}, err
	}
	return Quantity{Value: v, Bound: b}, nil
}

// Distance is the straight-line distance between two points.
type Distance struct {
	// Delta is B - A in mm and Length its length.
	Delta  r3.Vec
	Length float64
}

// Between returns the distance from a to b.
func Between(a, b r3.Vec) Distance {
	d := b.Sub(a)
	return Distance{Delta: d, Length: d.Len()}
}

// FaceArea returns the area in mm² of the given triangles of the prepared mesh,
// numbered as in its Indices. It is the area of the tessellation: a curved face
// is under the source face's area by the facets' sagitta, which is below the
// chord tolerance, in relative terms by about chord/radius.
func FaceArea(m *meshprep.Mesh, triangles []int) float64 {
	var sum float64
	for _, t := range triangles {
		if t < 0 || 3*t+3 > len(m.Indices) {
			continue
		}
		a, b, c := local(m, m.Indices[3*t]), local(m, m.Indices[3*t+1]), local(m, m.Indices[3*t+2])
		sum += b.Sub(a).Cross(c.Sub(a)).Len() / 2
	}
	return sum
}

func local(m *meshprep.Mesh, v uint32) r3.Vec {
	p := m.Positions[3*v : 3*v+3]
	return r3.Vec{X: float64(p[0]), Y: float64(p[1]), Z: float64(p[2])}
}

// ChainLength returns the length in mm of the given edge segments of the
// prepared mesh, numbered as in its EdgeSegments. It is the length of the
// polyline: a curved edge is under the source edge's length by the sagitta of
// its chords, in relative terms by about chord/radius.
func ChainLength(m *meshprep.Mesh, segments []int) float64 {
	var sum float64
	for _, k := range segments {
		if k < 0 || 6*k+6 > len(m.EdgeSegments) {
			continue
		}
		s := m.EdgeSegments[6*k : 6*k+6]
		a := r3.Vec{X: float64(s[0]), Y: float64(s[1]), Z: float64(s[2])}
		b := r3.Vec{X: float64(s[3]), Y: float64(s[4]), Z: float64(s[5])}
		sum += b.Sub(a).Len()
	}
	return sum
}
