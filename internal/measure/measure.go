// Package measure computes what the viewer reports about bodies, faces, edges
// and points. A body's area, volume and bounds are decad's own readings of its
// mesh, each with decad's bound. A body's centroid and inertia, a face's area
// and an edge's length are computed here from the mesh, because decad's public
// API has no reading of them for a mesh body; they are exact for the mesh and
// differ from the source solid by the tessellation (see the doc of each
// function). The package never recovers from a panic.
package measure

import (
	"math"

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
	// Centroid is the centre of volume in mm and Inertia the inertia tensor
	// about it for unit density in mm^5, both of the mesh's enclosed volume.
	// HasMass is false when there is no volume.
	Centroid r3.Vec
	Inertia  Inertia
	HasMass  bool
}

// Inertia is a symmetric inertia tensor. Mixed entries include the physical
// minus sign.
type Inertia struct {
	XX, YY, ZZ, XY, XZ, YZ float64
}

// Scale returns the tensor multiplied by k.
func (i Inertia) Scale(k float64) Inertia {
	return Inertia{XX: i.XX * k, YY: i.YY * k, ZZ: i.ZZ * k, XY: i.XY * k, XZ: i.XZ * k, YZ: i.YZ * k}
}

// MassGrams returns the mass in grams of volumeMM3 at a density in g/cm³.
func MassGrams(volumeMM3, densityGPerCM3 float64) float64 {
	return volumeMM3 / 1000 * densityGPerCM3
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
	out.Centroid, out.Inertia, out.HasMass = centroidAndInertia(m)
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

// centroidAndInertia integrates over the tetrahedra from a reference point to
// each triangle, with signs, which is exact for a closed mesh. The reference
// is the bounds centre, so the sums stay small for bodies far from the origin.
// It returns false when the signed volume is not positive.
func centroidAndInertia(m *decad.MeshBody) (r3.Vec, Inertia, bool) {
	box := m.Bounds()
	ref := box.Min.Add(box.Max).Scale(0.5)
	verts, tris := m.Vertices(), m.Triangles()

	var vol float64
	var first r3.Vec
	// second[i][j] accumulates the integral of x_i x_j over the volume.
	var second [3][3]float64
	for _, t := range tris {
		a, b, c := verts[t[0]].Sub(ref), verts[t[1]].Sub(ref), verts[t[2]].Sub(ref)
		v := a.Dot(b.Cross(c)) / 6
		vol += v
		first = first.Add(a.Add(b).Add(c).Scale(v / 4))
		pts := [3][3]float64{{a.X, a.Y, a.Z}, {b.X, b.Y, b.Z}, {c.X, c.Y, c.Z}}
		for i := range 3 {
			for j := range 3 {
				// The tetrahedron (0, a, b, c): V/20 * (sum_k p_ki p_kj + (sum_k p_ki)(sum_l p_lj)).
				var diag, si, sj float64
				for k := range 3 {
					diag += pts[k][i] * pts[k][j]
					si += pts[k][i]
					sj += pts[k][j]
				}
				second[i][j] += v / 20 * (diag + si*sj)
			}
		}
	}
	if !(vol > 0) || math.IsInf(vol, 0) {
		return r3.Vec{X: 0, Y: 0, Z: 0}, Inertia{XX: 0, YY: 0, ZZ: 0, XY: 0, XZ: 0, YZ: 0}, false
	}
	local := first.Scale(1 / vol)
	// Move the second moments to the centroid: E[xx] - V c c^T.
	cc := [3]float64{local.X, local.Y, local.Z}
	var cm [3][3]float64
	for i := range 3 {
		for j := range 3 {
			cm[i][j] = second[i][j] - vol*cc[i]*cc[j]
		}
	}
	inertia := Inertia{
		XX: cm[1][1] + cm[2][2], YY: cm[0][0] + cm[2][2], ZZ: cm[0][0] + cm[1][1],
		XY: -cm[0][1], XZ: -cm[0][2], YZ: -cm[1][2],
	}
	return ref.Add(local), inertia, true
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
