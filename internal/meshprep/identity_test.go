package meshprep_test

import (
	"bytes"
	"math"
	"slices"
	"testing"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/fixture"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/meshprep"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// roundedBox decodes the rounded box through L1 at the test chord and prepares
// it with decad's identity.
func roundedBox(t testing.TB) (*load.Body, *meshprep.Mesh) {
	t.Helper()
	lim := load.DefaultLimits()
	lim.ChordMM = chordMM
	bodies, err := load.Decode(t.Context(), bytes.NewReader(fixture.Wire(t, "rounded-box")), lim)
	require.NoError(t, err)
	require.Len(t, bodies, 1)
	require.NotNil(t, bodies[0].Identity)
	out, err := meshprep.PrepareIdentity(t.Context(), bodies[0].Mesh, bodies[0].Identity, meshprep.DefaultOptions())
	require.NoError(t, err)
	return &bodies[0], out
}

// TestIdentityFacesAndEdges catches faces and edges taken from the crease angle
// instead of from decad: the 20 x 10 x 5 box with four 2 mm fillets along X has
// ten faces (six planes and four quarter cylinders) and 24 edges (eight lines
// along X where a fillet meets a plane, and per end the four straight sides of
// the rounded rectangle and its four quarter arcs). The crease angle merges
// each tangent fillet with the planes beside it and finds neither the tangent
// lines nor the arcs, so it cannot give these counts.
func TestIdentityFacesAndEdges(t *testing.T) {
	_, m := roundedBox(t)
	require.Equal(t, 10, m.Faces)
	require.Equal(t, 24, m.Chains)

	old := prepare(t, mesh(t, "rounded-box"))
	require.Less(t, old.Faces, 10, "the crease angle merges tangent fillets into their neighbours")

	// Every edge has segments, and its polyline lies between the chord-inscribed
	// and true length. Lines: 8 of 20 mm along X, and per end 2 of 6 mm and
	// 2 of 1 mm. Arcs: 8 quarter arcs of radius 2, true length pi.
	length := make([]float64, m.Chains)
	for k, c := range m.EdgeChain {
		a := r3.Vec{X: float64(m.EdgeSegments[6*k]), Y: float64(m.EdgeSegments[6*k+1]), Z: float64(m.EdgeSegments[6*k+2])}
		b := r3.Vec{X: float64(m.EdgeSegments[6*k+3]), Y: float64(m.EdgeSegments[6*k+4]), Z: float64(m.EdgeSegments[6*k+5])}
		length[c] += b.Sub(a).Len()
	}
	var lines, arcs []float64
	for _, l := range length {
		require.Positive(t, l)
		if l > 3.2 || math.Abs(l-1) < 1e-5 || math.Abs(l-6) < 1e-5 {
			lines = append(lines, l)
			continue
		}
		arcs = append(arcs, l)
	}
	slices.Sort(lines)
	require.Len(t, lines, 16)
	require.Len(t, arcs, 8)
	for i, want := range []float64{1, 1, 1, 1, 6, 6, 6, 6, 20, 20, 20, 20, 20, 20, 20, 20} {
		require.InDelta(t, want, lines[i], vtest.Bound(want, 16))
	}
	for _, l := range arcs {
		require.LessOrEqual(t, l, math.Pi)
		require.Greater(t, l, math.Pi-math.Pi/2*chordMM)
	}
}

// TestIdentityFaceGeometry catches triangles given to the wrong face: each
// triangle of a plane lies in one of the box's coordinate planes (x = 0 and 20,
// y = 0 and 10 on the 1 mm strips, z = 0 and 5, or the 6 mm wide y and z spans),
// and each triangle of a fillet has all three vertices 2 mm from that fillet's
// axis, one of four lines along X at (y, z) = (2, 3), (8, 3), (2, 2) or (8, 2).
func TestIdentityFaceGeometry(t *testing.T) {
	b, m := roundedBox(t)
	axes := [4][2]float64{{2, 3}, {8, 3}, {2, 2}, {8, 2}}
	flatSeen := map[int32]bool{}
	roundSeen := map[int32]bool{}
	for tri, f := range m.TriFace {
		var pts [3]r3.Vec
		for k := range 3 {
			pts[k] = world(m, int(m.Indices[3*tri+k]))
		}
		kind := b.Identity.Faces[f].Kind()
		if kind == decad.KindPlane {
			flatSeen[f] = true
			inPlane := false
			for _, axis := range [3]func(r3.Vec) float64{
				func(p r3.Vec) float64 { return p.X }, func(p r3.Vec) float64 { return p.Y }, func(p r3.Vec) float64 { return p.Z },
			} {
				if math.Abs(axis(pts[0])-axis(pts[1])) < 1e-5 && math.Abs(axis(pts[0])-axis(pts[2])) < 1e-5 {
					inPlane = true
				}
			}
			require.True(t, inPlane, "triangle %d of a plane face is not in a coordinate plane", tri)
			continue
		}
		require.Equal(t, decad.KindCylinder, kind)
		roundSeen[f] = true
		near := false
		for _, a := range axes {
			on := true
			for _, p := range pts {
				on = on && math.Abs(math.Hypot(p.Y-a[0], p.Z-a[1])-2) < 1e-5
			}
			near = near || on
		}
		require.True(t, near, "triangle %d of a fillet is not 2 mm from a fillet axis", tri)
	}
	require.Len(t, flatSeen, 6)
	require.Len(t, roundSeen, 4)
}

// TestIdentityMismatch catches an identity that does not fit the mesh being
// read as if it did: a triangle map of the wrong length, a face past the face
// count and a vertex past the vertex count are load.ErrMalformed.
func TestIdentityMismatch(t *testing.T) {
	lim := load.DefaultLimits()
	bodies, err := load.Decode(t.Context(), bytes.NewReader(fixture.Wire(t, "box")), lim)
	require.NoError(t, err)
	b := bodies[0]
	require.NotNil(t, b.Identity)

	short := *b.Identity
	short.TriFace = short.TriFace[1:]
	badFace := *b.Identity
	badFace.TriFace = slices.Clone(badFace.TriFace)
	badFace.TriFace[0] = int32(len(badFace.Faces))
	badVert := *b.Identity
	badVert.EdgeVerts = slices.Clone(badVert.EdgeVerts)
	badVert.EdgeVerts[0] = []int{0, b.Mesh.Report().Vertices}
	for name, id := range map[string]*load.Identity{"short": &short, "face": &badFace, "vertex": &badVert} {
		t.Run(name, func(t *testing.T) {
			_, err := meshprep.PrepareIdentity(t.Context(), b.Mesh, id, meshprep.DefaultOptions())
			require.ErrorIs(t, err, load.ErrMalformed)
		})
	}
}
