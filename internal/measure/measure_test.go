package measure_test

import (
	"bytes"
	"math"
	"testing"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/fixture"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/measure"
	"github.com/lestrrat-3d/decad-viewer/internal/meshprep"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/r3"
	"github.com/lestrrat-3d/units"
	"github.com/stretchr/testify/require"
)

// fineChord is the chord curved fixtures are tessellated at: a power of two.
const fineChord = 0x1p-4

// massChord is the chord the rotated cylinder is tessellated at for its mass
// properties. decad cannot prove the inertia tensor of that mesh positive at
// chords from about 0.06 mm up, so the mass tests read it finer.
const massChord = 0x1p-5

// decoded returns the fixture's mesh body and its prepared mesh at fineChord.
func decoded(t testing.TB, name string) (*decad.MeshBody, *meshprep.Mesh) {
	t.Helper()
	return decodedAt(t, name, fineChord)
}

// decodedAt is decoded at the given chord.
func decodedAt(t testing.TB, name string, chord float64) (*decad.MeshBody, *meshprep.Mesh) {
	t.Helper()
	lim := load.DefaultLimits()
	lim.ChordMM = chord
	bodies, err := load.Decode(t.Context(), bytes.NewReader(fixture.Wire(t, name)), lim)
	require.NoError(t, err)
	m, err := meshprep.Prepare(t.Context(), bodies[0].Mesh, meshprep.DefaultOptions())
	require.NoError(t, err)
	return bodies[0].Mesh, m
}

// faceTriangles returns the triangle numbers of every face.
func faceTriangles(m *meshprep.Mesh) [][]int {
	out := make([][]int, m.Faces)
	for t, f := range m.TriFace {
		out[f] = append(out[f], t)
	}
	return out
}

func chainSegments(m *meshprep.Mesh) [][]int {
	out := make([][]int, m.Chains)
	for k, c := range m.EdgeChain {
		out[c] = append(out[c], k)
	}
	return out
}

// float32Slack is the area a face can move by when each of its vertices is
// stored as float32: the perimeter of every triangle times the spacing of
// float32 at the largest coordinate.
func float32Slack(m *meshprep.Mesh) float64 {
	var perimeter float64
	for t := range len(m.Indices) / 3 {
		var p [3]r3.Vec
		for k := range 3 {
			v := int(m.Indices[3*t+k])
			p[k] = r3.Vec{X: float64(m.Positions[3*v]), Y: float64(m.Positions[3*v+1]), Z: float64(m.Positions[3*v+2])}
		}
		perimeter += p[1].Sub(p[0]).Len() + p[2].Sub(p[1]).Len() + p[0].Sub(p[2]).Len()
	}
	extent := m.Max.Sub(m.Min).Len()
	return perimeter * float64(math.Nextafter32(float32(extent), math.MaxFloat32)-float32(extent))
}

// TestBoxProperties catches a wrong reading of a body whose answers are
// analytic: the 20 x 10 x 5 box has area 700, volume 1000 (both exact in decad),
// exact bounds, its centroid at the centre, and the inertia of a cuboid about it,
// V/12 (b² + c²) per axis at unit density.
func TestBoxProperties(t *testing.T) {
	mesh, _ := decoded(t, "box")
	b, err := measure.Measure(mesh)
	require.NoError(t, err)

	require.Equal(t, r3.Vec{X: 0, Y: 0, Z: 0}, b.Min)
	require.Equal(t, r3.Vec{X: 20, Y: 10, Z: 5}, b.Max)
	require.True(t, b.Closed)
	require.Equal(t, 1, b.Shells)
	require.InDelta(t, 700, b.Area.Value, slack(b.Area.Bound+vtest.Bound(700, 8)))
	require.True(t, b.HasVolume)
	require.InDelta(t, 1000, b.Volume.Value, slack(b.Volume.Bound+vtest.Bound(1000, 8)))

	require.InDelta(t, 1.0, measure.MassGrams(1000, 1), vtest.Bound(1, 4))
	require.InDelta(t, 7.85, measure.MassGrams(1000, 7.85), vtest.Bound(8, 4))

	// Mass at 1 and 7.85 g/cm³ from decad: rho V, centre at the middle, V/12 (b² + c²).
	for _, rho := range []float64{1, 7.85} {
		m, err := measure.MassProperties(t.Context(), mesh, rho)
		require.NoError(t, err)
		require.InDelta(t, rho*1000/1000, m.Mass.Value, slack(vtest.Bound(rho*8, 8), m.Mass.Bound))
		require.InDelta(t, 10, m.Center[0].Value, slack(vtest.Bound(100, 64), m.Center[0].Bound))
		require.InDelta(t, 5, m.Center[1].Value, slack(vtest.Bound(100, 64), m.Center[1].Bound))
		require.InDelta(t, 2.5, m.Center[2].Value, slack(vtest.Bound(100, 64), m.Center[2].Bound))
		// V rho / 1000 g/mm³ times (b² + c²) / 12 mm².
		k := 1000 * rho / 1000 / 12
		itol := vtest.Bound(k*500, 64)
		require.InDelta(t, k*(10*10+5*5), m.Inertia.XX.Value, slack(itol, m.Inertia.XX.Bound))
		require.InDelta(t, k*(20*20+5*5), m.Inertia.YY.Value, slack(itol, m.Inertia.YY.Bound))
		require.InDelta(t, k*(20*20+10*10), m.Inertia.ZZ.Value, slack(itol, m.Inertia.ZZ.Bound))
		require.InDelta(t, 0, m.Inertia.XY.Value, slack(itol, m.Inertia.XY.Bound))
		require.InDelta(t, 0, m.Inertia.XZ.Value, slack(itol, m.Inertia.XZ.Bound))
		require.InDelta(t, 0, m.Inertia.YZ.Value, slack(itol, m.Inertia.YZ.Bound))
	}
}

// TestCylinderProperties catches centroid and inertia errors on a body placed
// off every axis: the Ø12 x 30 cylinder rotated about (1, 2, 3) has its
// centroid at the rotated (0, 0, 15) and the inertia of a cylinder, axial
// m r² / 2 and transverse m (3 r² + h²) / 12, rotated into world axes: the
// tensor is I_perp E + (I_ax - I_perp) d dᵀ for the axis direction d, with the
// physical sign on its mixed entries. The tessellation lies inside the true cylinder, so its values are under the true
// ones by at most 4 chord / r in relative terms.
func TestCylinderProperties(t *testing.T) {
	const radius, height = 6.0, 30.0
	mesh, _ := decodedAt(t, "cylinder-rotated", massChord)
	m, err := measure.MassProperties(t.Context(), mesh, 1)
	require.NoError(t, err)

	rot := fixture.CylinderRotation(t)
	d := rot.ApplyDir(r3.Vec{X: 0, Y: 0, Z: 1})
	centre := rot.ApplyDir(r3.Vec{X: 0, Y: 0, Z: height / 2})
	got := r3.Vec{X: m.Center[0].Value, Y: m.Center[1].Value, Z: m.Center[2].Value}
	require.InDelta(t, 0, got.Sub(centre).Len(), slack(massChord))

	vol := math.Pi * radius * radius * height
	rel := 4 * massChord / radius
	axial := vol * radius * radius / 2
	perp := vol * (3*radius*radius + height*height) / 12
	// The tensor itself already carries the physical sign of its mixed entries.
	// At 1 g/cm³ the moments of unit density are in g·mm² after the factor 1e-3.
	const k = 1e-3
	want := struct{ XX, YY, ZZ, XY, XZ, YZ float64 }{
		XX: k * (perp + (axial-perp)*d.X*d.X), YY: k * (perp + (axial-perp)*d.Y*d.Y), ZZ: k * (perp + (axial-perp)*d.Z*d.Z),
		XY: k * (axial - perp) * d.X * d.Y, XZ: k * (axial - perp) * d.X * d.Z, YZ: k * (axial - perp) * d.Y * d.Z,
	}
	scale := k * perp
	require.InDelta(t, want.XX, m.Inertia.XX.Value, slack(rel*scale))
	require.InDelta(t, want.YY, m.Inertia.YY.Value, slack(rel*scale))
	require.InDelta(t, want.ZZ, m.Inertia.ZZ.Value, slack(rel*scale))
	require.InDelta(t, want.XY, m.Inertia.XY.Value, slack(rel*scale))
	require.InDelta(t, want.XZ, m.Inertia.XZ.Value, slack(rel*scale))
	require.InDelta(t, want.YZ, m.Inertia.YZ.Value, slack(rel*scale))
}

// TestMassAgainstDecad catches a mass-property error that the analytic bodies
// miss: for the plate with a hole and the rotated cylinder, decad's own
// MassProperties of the source solid at 1 g/cm³ agrees with decad's reading of
// the tessellated mesh within both bounds plus the tessellation allowance
// 4 chord / r, for mass, centre and the diagonal of the inertia.
func TestMassAgainstDecad(t *testing.T) {
	for name, radius := range map[string]float64{"plate-hole": 5, "cylinder-rotated": 6} {
		t.Run(name, func(t *testing.T) {
			mesh, _ := decodedAt(t, name, massChord)
			m, err := measure.MassProperties(t.Context(), mesh, 1)
			require.NoError(t, err)
			src := fixture.Build(t, name)
			props, err := src.MassProperties(t.Context(), units.GramsPerCubicCentimeter(1))
			require.NoError(t, err)

			mass, err := props.Mass.Value.In(units.Gram)
			require.NoError(t, err)
			massBound, err := props.Mass.Bound.In(units.Gram)
			require.NoError(t, err)
			rel := 4 * massChord / radius
			require.InDelta(t, mass, m.Mass.Value, slack(massBound+m.Mass.Bound+rel*mass))

			inertia := func(q decad.Measurement) (float64, float64) {
				v, err := q.Value.In(units.KilogramSquareMillimeter)
				require.NoError(t, err)
				bd, err := q.Bound.In(units.KilogramSquareMillimeter)
				require.NoError(t, err)
				return v * 1000, bd * 1000
			}
			for _, p := range []struct {
				want decad.Measurement
				got  measure.Quantity
			}{
				{props.Inertia.XX, m.Inertia.XX}, {props.Inertia.YY, m.Inertia.YY}, {props.Inertia.ZZ, m.Inertia.ZZ},
			} {
				v, bd := inertia(p.want)
				require.InDelta(t, v, p.got.Value, slack(bd+p.got.Bound+rel*v))
			}
			c := props.Center.Value
			got := r3.Vec{X: m.Center[0].Value, Y: m.Center[1].Value, Z: m.Center[2].Value}
			require.InDelta(t, 0, got.Sub(c).Len(), slack(massChord+vtest.Bound(100, 16)))
		})
	}
}

// TestFaceAreas catches face areas that disagree with the whole: the face areas
// of every fixture sum to decad's own area of the mesh within decad's bound and
// the float32 storage of the prepared positions; each face of the box is its
// analytic area; the wall of the cylinder is under 2 pi r h by at most
// 2 pi h chord.
func TestFaceAreas(t *testing.T) {
	for _, name := range fixture.Names() {
		t.Run(name, func(t *testing.T) {
			mesh, m := decoded(t, name)
			var sum float64
			for _, tris := range faceTriangles(m) {
				sum += measure.FaceArea(m, tris)
			}
			area, err := mesh.Area()
			require.NoError(t, err)
			v, err := area.Value.In(units.SquareMillimeters(1).Unit())
			require.NoError(t, err)
			bound, err := area.Bound.In(units.SquareMillimeters(1).Unit())
			require.NoError(t, err)
			require.InDelta(t, v, sum, slack(bound+float32Slack(m)+vtest.Bound(v, 64)))
		})
	}

	_, box := decoded(t, "box")
	var areas []float64
	for _, tris := range faceTriangles(box) {
		areas = append(areas, measure.FaceArea(box, tris))
	}
	require.ElementsMatch(t, []float64{200, 200, 100, 100, 50, 50}, roundAll(areas))

	_, cyl := decoded(t, "cylinder-rotated")
	var wall float64
	for _, tris := range faceTriangles(cyl) {
		wall = max(wall, measure.FaceArea(cyl, tris))
	}
	const radius, height = 6.0, 30.0
	require.InDelta(t, 2*math.Pi*radius*height, wall, slack(2*math.Pi*height*fineChord))
	require.Less(t, wall, 2*math.Pi*radius*height, "an inscribed polygon is smaller than the circle")
}

func roundAll(v []float64) []float64 {
	out := make([]float64, len(v))
	for i, x := range v {
		out[i] = math.Round(x)
	}
	return out
}

// TestChainLengths catches edge lengths off by units or by the wrong segments:
// every box edge is 20, 10 or 5 mm exactly, and each rim of the plate's hole is
// under 2 pi r by at most 2 pi chord.
func TestChainLengths(t *testing.T) {
	_, box := decoded(t, "box")
	var lengths []float64
	for _, segs := range chainSegments(box) {
		lengths = append(lengths, measure.ChainLength(box, segs))
	}
	require.ElementsMatch(t, []float64{20, 20, 20, 20, 10, 10, 10, 10, 5, 5, 5, 5}, roundAll(lengths))
	for _, l := range lengths {
		require.InDelta(t, math.Round(l), l, vtest.Bound(20, 8))
	}

	_, plate := decoded(t, "plate-hole")
	rims := 0
	for _, segs := range chainSegments(plate) {
		l := measure.ChainLength(plate, segs)
		if math.Abs(l-2*math.Pi*5) < 1 {
			rims++
			require.InDelta(t, 2*math.Pi*5, l, slack(2*math.Pi*fineChord))
			require.Less(t, l, 2*math.Pi*5)
		}
	}
	require.Equal(t, 2, rims)
}

// TestBetween catches a sign or axis error in the distance: (1, 2, -3) to
// (4, 6, 9) is (3, 4, 12), whose length is exactly 13.
func TestBetween(t *testing.T) {
	d := measure.Between(r3.Vec{X: 1, Y: 2, Z: -3}, r3.Vec{X: 4, Y: 6, Z: 9})
	require.Equal(t, r3.Vec{X: 3, Y: 4, Z: 12}, d.Delta)
	require.Equal(t, 13.0, d.Length)
}

// TestOpenSheet catches a volume or mass reported for a sheet: the open sheet has
// its decad area and bounds and no volume or mass.
func TestOpenSheet(t *testing.T) {
	mesh, _ := decoded(t, "sheet-open")
	b, err := measure.Measure(mesh)
	require.NoError(t, err)
	require.False(t, b.Closed)
	require.False(t, b.HasVolume)
	_, err = measure.MassProperties(t.Context(), mesh, 1)
	require.ErrorIs(t, err, decad.ErrNotSolid)
	// Two walls, 20 x 5 and 10 x 5.
	require.InDelta(t, 150, b.Area.Value, slack(b.Area.Bound+vtest.Bound(150, 8)))
}

// TestFarFromOrigin catches precision lost on a body far from the origin: the
// box translated by 2^20 mm keeps its centroid offset, volume and inertia.
func TestFarFromOrigin(t *testing.T) {
	const far = 1 << 20
	box, err := decad.NewMeshBody(t.Context(), cube(far), cubeTris())
	require.NoError(t, err)
	b, err := measure.Measure(box)
	require.NoError(t, err)
	require.InDelta(t, 8, b.Volume.Value, slack(vtest.Bound(8, 8)+b.Volume.Bound))
	m, err := measure.MassProperties(t.Context(), box, 1)
	require.NoError(t, err)
	require.InDelta(t, far+1, m.Center[0].Value, slack(vtest.Bound(far, 16), m.Center[0].Bound))
	// 8 mm³ at 1e-3 g/mm³: V rho / 12 (4 + 4) g·mm².
	require.InDelta(t, 8.0/1000/12*(4+4), m.Inertia.XX.Value, slack(vtest.Bound(1, 64), m.Inertia.XX.Bound))
}

// cube returns the vertices of the 2 mm cube at (far, far, far) to +2.
func cube(far float64) []r3.Vec {
	var out []r3.Vec
	for i := range 8 {
		out = append(out, r3.Vec{
			X: far + float64(i&1)*2, Y: far + float64(i>>1&1)*2, Z: far + float64(i>>2&1)*2,
		})
	}
	return out
}

// cubeTris returns outward counter-clockwise triangles of cube's vertices
// (vertex i has bit 0 = x, bit 1 = y, bit 2 = z).
func cubeTris() [][3]int {
	return [][3]int{
		{0, 2, 1}, {1, 2, 3}, // z = 0, normal -Z
		{4, 5, 6}, {5, 7, 6}, // z = 2
		{0, 1, 4}, {1, 5, 4}, // y = 0
		{2, 6, 3}, {3, 6, 7}, // y = 2
		{0, 4, 2}, {2, 4, 6}, // x = 0
		{1, 3, 5}, {3, 7, 5}, // x = 2
	}
}

// slack sums the parts of a tolerance: decad's bounds, rounding bounds and the
// tessellation allowance.
func slack(parts ...float64) float64 {
	var sum float64
	for _, p := range parts {
		sum += p
	}
	return sum
}
