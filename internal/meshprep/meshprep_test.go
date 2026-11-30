package meshprep_test

import (
	"bytes"
	"math"
	"testing"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/fixture"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/meshprep"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/r3"
	"github.com/lestrrat-3d/units"
	"github.com/stretchr/testify/require"
)

// chordMM is the chord curved fixtures are tessellated at. A power of two.
const chordMM = 0.5

// fineChordMM is the chord for the crease tests: the facets of a 5 mm radius
// circle then meet at about 18 degrees, 12 degrees under the 30 degree
// threshold, so smoothing does not depend on rounding.
const fineChordMM = 0x1p-4

// mesh decodes a fixture through L1 at the default test chord.
func mesh(t testing.TB, name string) *decad.MeshBody { return meshAt(t, name, chordMM) }

// meshAt decodes a fixture through L1, the real producer of L3's input.
func meshAt(t testing.TB, name string, chord float64) *decad.MeshBody {
	t.Helper()
	lim := load.DefaultLimits()
	lim.ChordMM = chord
	bodies, err := load.Decode(t.Context(), bytes.NewReader(fixture.Wire(t, name)), lim)
	require.NoError(t, err)
	require.Len(t, bodies, 1)
	return bodies[0].Mesh
}

func prepare(t testing.TB, m *decad.MeshBody) *meshprep.Mesh {
	t.Helper()
	out, err := meshprep.Prepare(t.Context(), m, meshprep.DefaultOptions())
	require.NoError(t, err)
	return out
}

// world returns output vertex i as a world position: float32 position plus
// origin, computed in float64.
func world(m *meshprep.Mesh, i int) r3.Vec {
	return r3.Vec{
		X: float64(m.Positions[3*i]) + m.Origin.X,
		Y: float64(m.Positions[3*i+1]) + m.Origin.Y,
		Z: float64(m.Positions[3*i+2]) + m.Origin.Z,
	}
}

func normal(m *meshprep.Mesh, i int) r3.Vec {
	return r3.Vec{X: float64(m.Normals[3*i]), Y: float64(m.Normals[3*i+1]), Z: float64(m.Normals[3*i+2])}
}

// triangles returns the output as world vertices and index triples, for the
// shared triangle-set comparison.
func triangles(m *meshprep.Mesh) ([]r3.Vec, [][3]int) {
	verts := make([]r3.Vec, len(m.Positions)/3)
	for i := range verts {
		verts[i] = world(m, i)
	}
	tris := make([][3]int, len(m.Indices)/3)
	for i := range tris {
		tris[i] = [3]int{int(m.Indices[3*i]), int(m.Indices[3*i+1]), int(m.Indices[3*i+2])}
	}
	return verts, tris
}

// TestTrianglePreservation catches dropped, duplicated or flipped triangles
// and moved vertices: on the planar fixtures every coordinate is a dyadic
// float32, so the output triangles equal the source's as a multiset with
// cyclic order kept.
func TestTrianglePreservation(t *testing.T) {
	for _, name := range []string{"box", "sheet-open"} {
		t.Run(name, func(t *testing.T) {
			src := mesh(t, name)
			out := prepare(t, src)
			require.Zero(t, out.Degenerate)
			gotV, gotT := triangles(out)
			vtest.RequireSameTriangleSet(t, src.Vertices(), src.Triangles(), gotV, gotT)
		})
	}
}

// recentreTol is half a float32 ulp plus the rounding of the float64 addition
// of the origin (2 operations).
func recentreTol(half, scale float64) float64 { return half + vtest.Bound(scale, 2) }

// smoothingEpsilon is the largest relative volume change smoothing can cause:
// a smooth normal tilts away from its face normal by less than the crease
// angle, which scales each term of the volume sum by at least cos(angle).
func smoothingEpsilon() float64 { return 1 - math.Cos(meshprep.DefaultOptions().CreaseAngle) }

// TestRecentrePrecision catches position jitter: every output position, added
// back to the origin, is within half a float32 ulp (at the largest local
// coordinate) of the source vertex, plus the rounding of the float64 addition.
func TestRecentrePrecision(t *testing.T) {
	for _, name := range []string{"plate-hole", "cylinder-rotated", "cone"} {
		t.Run(name, func(t *testing.T) {
			src := mesh(t, name)
			out := prepare(t, src)
			verts, tris := src.Vertices(), src.Triangles()
			require.Len(t, out.Indices, 3*len(tris))

			// The largest local coordinate bounds every float32 spacing used.
			half := 0.0
			for _, v := range verts {
				local := v.Sub(out.Origin)
				m := float32(max(math.Abs(local.X), math.Abs(local.Y), math.Abs(local.Z)))
				half = max(half, float64(math.Nextafter32(m, float32(math.Inf(1)))-m)/2)
			}
			scale := max(math.Abs(out.Origin.X), math.Abs(out.Origin.Y), math.Abs(out.Origin.Z)) + 1
			for i, tri := range tris {
				for k, vi := range tri {
					got := world(out, int(out.Indices[3*i+k]))
					require.InDelta(t, verts[vi].X, got.X, recentreTol(half, scale))
					require.InDelta(t, verts[vi].Y, got.Y, recentreTol(half, scale))
					require.InDelta(t, verts[vi].Z, got.Z, recentreTol(half, scale))
				}
			}
		})
	}
}

// TestFarOffsetBody catches precision lost before recentring: the box moved
// 2^20 mm from the origin keeps exact float32 positions of at most 10 mm, and
// its triangles come back exactly where they were.
func TestFarOffsetBody(t *testing.T) {
	const shift = 1 << 20
	src := mesh(t, "box")
	verts := src.Vertices()
	for i := range verts {
		verts[i] = verts[i].Add(r3.Vec{X: shift, Y: shift, Z: shift})
	}
	moved, err := decad.NewMeshBody(t.Context(), verts, src.Triangles())
	require.NoError(t, err)
	out := prepare(t, moved)

	for _, p := range out.Positions {
		require.LessOrEqual(t, math.Abs(float64(p)), 10.0)
	}
	gotV, gotT := triangles(out)
	vtest.RequireSameTriangleSet(t, verts, src.Triangles(), gotV, gotT)
}

// TestFlatNormals catches a wrong normal formula: on the box every output
// normal equals the unit cross product of its source triangle. The box's
// vectors are small integers, so the float64 result is exact.
func TestFlatNormals(t *testing.T) {
	src := mesh(t, "box")
	out := prepare(t, src)
	verts, tris := src.Vertices(), src.Triangles()
	for i, tri := range tris {
		a, b, c := verts[tri[0]], verts[tri[1]], verts[tri[2]]
		want, ok := b.Sub(a).Cross(c.Sub(a)).Normalize()
		require.True(t, ok)
		for k := range 3 {
			require.Equal(t, want, normal(out, int(out.Indices[3*i+k])), "triangle %d corner %d", i, k)
		}
	}
}

// signedVolume returns the volume enclosed by the output, from its normals and
// the source vertices: the sum of area * (n . centroid) / 3.
func signedVolume(t testing.TB, out *meshprep.Mesh, verts []r3.Vec, tris [][3]int) float64 {
	t.Helper()
	var sum float64
	for i, tri := range tris {
		a, b, c := verts[tri[0]], verts[tri[1]], verts[tri[2]]
		area := b.Sub(a).Cross(c.Sub(a)).Len() / 2
		n := normal(out, int(out.Indices[3*i]))
		centroid := a.Add(b).Add(c).Scale(1.0 / 3)
		sum += area * n.Dot(centroid)
	}
	return sum / 3
}

// TestOutwardNormals catches normals flipped for solids: on the planar closed
// fixtures the volume from the prepared normals is positive and equals decad's
// volume of the mesh. The cavity's inner void has inward-facing normals, which
// subtract.
func TestOutwardNormals(t *testing.T) {
	for _, name := range []string{"box", "cavity"} {
		t.Run(name, func(t *testing.T) {
			src := mesh(t, name)
			out := prepare(t, src)
			want, err := src.Volume()
			require.NoError(t, err)
			wantMM3, err := want.Value.In(units.CubicMillimeters(1).Unit())
			require.NoError(t, err)
			boundMM3, err := want.Bound.In(units.CubicMillimeters(1).Unit())
			require.NoError(t, err)

			got := signedVolume(t, out, src.Vertices(), src.Triangles())
			require.Positive(t, got)
			require.InDelta(t, wantMM3, got, volumeTol(boundMM3, wantMM3))
		})
	}
}

// volumeTol is decad's bound plus rounding of the sum over the longest path:
// 64 operations on values of the volume's magnitude times the extent.
func volumeTol(bound, volume float64) float64 { return bound + vtest.Bound(volume*40, 64) }

// TestCurvedNormalsPositive catches flipped normals on curved solids: the
// smooth normals still enclose a positive volume close to the source's.
func TestCurvedNormalsPositive(t *testing.T) {
	src := mesh(t, "plate-hole")
	out := prepare(t, src)
	got := signedVolume(t, out, src.Vertices(), src.Triangles())
	want, err := src.Volume()
	require.NoError(t, err)
	wantMM3, err := want.Value.In(units.CubicMillimeters(1).Unit())
	require.NoError(t, err)
	require.InEpsilon(t, wantMM3, got, smoothingEpsilon())
}

// TestCreaseSplit catches faceted curved walls and smoothed hard edges: on the
// rotated cylinder, every output normal is either parallel to the axis (a cap)
// or perpendicular to it (a smooth wall), never between, and both kinds exist.
func TestCreaseSplit(t *testing.T) {
	out := prepare(t, meshAt(t, "cylinder-rotated", fineChordMM))
	axis := fixture.CylinderRotation(t).ApplyDir(r3.Vec{X: 0, Y: 0, Z: 1})

	caps, walls := 0, 0
	for i := range len(out.Normals) / 3 {
		d := math.Abs(normal(out, i).Dot(axis))
		switch {
		case d > 1-f32Bound():
			caps++
		case d < f32Bound():
			walls++
		default:
			require.FailNow(t, "normal between cap and wall", "vertex %d: |n.axis| = %v", i, d)
		}
	}
	require.Positive(t, caps)
	require.Positive(t, walls)
}

// TestCreaseSplitCounts catches a wall vertex shared with a cap: the plate with
// a hole has a vertex on each hole rim that touches a cap triangle and wall
// facets, and each such source vertex yields two output vertices.
func TestCreaseSplitCounts(t *testing.T) {
	src := meshAt(t, "plate-hole", fineChordMM)
	out := prepare(t, src)

	// A hole-rim vertex lies 5 mm from the hole axis (x=20, y=15).
	rim := 0
	byPos := map[r3.Vec]int{}
	for i := range len(out.Positions) / 3 {
		w := world(out, i)
		if math.Abs(math.Hypot(w.X-20, w.Y-15)-5) < 0x1p-10 {
			rim++
			byPos[w]++
			// The wall normal is horizontal and points into the hole: within
			// the facet half-angle of the inward radial direction.
			if n := normal(out, i); math.Abs(n.Z) < 0.5 {
				require.InDelta(t, 0, n.Z, f32Bound())
				radial, _ := r3.Vec{X: 20 - w.X, Y: 15 - w.Y, Z: 0}.Normalize()
				require.GreaterOrEqual(t, n.Dot(radial), 1-fineChordMM/5)
			}
		}
	}
	require.Positive(t, rim)
	for pos, n := range byPos {
		// Top cap, bottom cap and walls: a rim vertex belongs to one cap and
		// one wall group, so two output vertices per source position.
		require.Equal(t, 2, n, "rim vertex %v", pos)
	}
}

// f32Bound is the rounding bound for the 8 operations that turn a float64 unit
// vector into float32 components and combine them: half an ulp, 2^-24, each.
func f32Bound() float64 { return 8 * 0x1p-24 }

// segmentLength returns the length of edge segment i.
func segmentLength(m *meshprep.Mesh, i int) float64 {
	s := m.EdgeSegments[6*i : 6*i+6]
	return r3.Vec{X: float64(s[3]), Y: float64(s[4]), Z: float64(s[5])}.
		Sub(r3.Vec{X: float64(s[0]), Y: float64(s[1]), Z: float64(s[2])}).Len()
}

func totalLength(m *meshprep.Mesh) float64 {
	var sum float64
	for i := range len(m.EdgeSegments) / 6 {
		sum += segmentLength(m, i)
	}
	return sum
}

// TestFeatureEdges catches missing or extra outline lines: the box has exactly
// 12 edges whose lengths sum to 4*(20+10+5); the open sheet has its boundary
// edges (decad's count) plus the one crease between its two walls, with the
// analytic perimeter 2*(20+10) + 2*5 plus the crease's 5.
func TestFeatureEdges(t *testing.T) {
	box := prepare(t, mesh(t, "box"))
	require.Len(t, box.EdgeSegments, 12*6)
	require.Equal(t, 140.0, totalLength(box)) // integers: every length is exact

	src := mesh(t, "sheet-open")
	sheet := prepare(t, src)
	require.Len(t, sheet.EdgeSegments, (src.Report().BoundaryEdges+1)*6)
	require.Equal(t, 75.0, totalLength(sheet))
}

// TestEdgesNeverOnFlatFaces catches a planar face's diagonal drawn as an edge:
// on the box every segment is axis-aligned.
func TestEdgesNeverOnFlatFaces(t *testing.T) {
	out := prepare(t, mesh(t, "box"))
	for i := range len(out.EdgeSegments) / 6 {
		s := out.EdgeSegments[6*i : 6*i+6]
		differing := 0
		for k := range 3 {
			if s[k] != s[3+k] {
				differing++
			}
		}
		require.Equal(t, 1, differing, "segment %d is diagonal", i)
	}
}

// TestFacesAndChains catches faces and edge chains that merge across a sharp
// edge or split along a smooth one. The expected counts are worked from the
// fixture geometry: a box has 6 faces and 12 edges; a plate with a through hole
// has top, bottom, 4 sides and the hole wall, and 12 outline edges plus 2 rims;
// a cylinder has two caps and a wall, and 2 rims; the open sheet of two walls
// has 2 faces and, per wall, a top and a bottom edge plus 3 vertical edges
// shared or at its ends.
func TestFacesAndChains(t *testing.T) {
	cases := []struct {
		name          string
		faces, chains int
		chord         float64
	}{
		{"box", 6, 12, chordMM},
		{"plate-hole", 7, 14, fineChordMM},
		{"cylinder-rotated", 3, 2, fineChordMM},
		{"cavity", 12, 24, chordMM},
		{"sheet-open", 2, 7, chordMM},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := prepare(t, meshAt(t, c.name, c.chord))
			require.Equal(t, c.faces, m.Faces)
			require.Equal(t, c.chains, m.Chains)
			require.Len(t, m.TriFace, len(m.Indices)/3)
			require.Len(t, m.EdgeChain, len(m.EdgeSegments)/6)
			for _, f := range m.TriFace {
				require.True(t, f >= 0 && int(f) < m.Faces)
			}
			// Every id is used: ids are dense.
			seen := map[int32]struct{}{}
			for _, f := range m.TriFace {
				seen[f] = struct{}{}
			}
			require.Len(t, seen, m.Faces)
			seen = map[int32]struct{}{}
			for _, ch := range m.EdgeChain {
				seen[ch] = struct{}{}
			}
			require.Len(t, seen, m.Chains)
		})
	}
}

// TestFaceTrianglesShareNormals catches a face that spans a sharp edge: all
// triangles of one face of the box have the same analytic normal axis.
func TestFaceTrianglesShareNormals(t *testing.T) {
	m := prepare(t, mesh(t, "box"))
	axes := map[int32]r3.Vec{}
	for tri := range len(m.Indices) / 3 {
		a, b, c := world(m, int(m.Indices[3*tri])), world(m, int(m.Indices[3*tri+1])), world(m, int(m.Indices[3*tri+2]))
		n, ok := b.Sub(a).Cross(c.Sub(a)).Normalize()
		require.True(t, ok)
		f := m.TriFace[tri]
		if want, seen := axes[f]; seen {
			require.InDelta(t, 0, n.Sub(want).Len(), vtest.Bound(1, 16))
			continue
		}
		axes[f] = n
	}
	require.Len(t, axes, 6)
}
