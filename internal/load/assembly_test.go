package load_test

import (
	"bytes"
	"io/fs"
	"testing"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/fixture"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// decodeAssembly decodes the assembly fixture's bytes at the test limits.
func decodeAssembly(t testing.TB, data []byte) []load.Body {
	t.Helper()
	bodies, err := load.Decode(t.Context(), bytes.NewReader(data), testLimits(chordMM))
	require.NoError(t, err)
	return bodies
}

// TestAssemblyPlacements catches a placement dropped, applied twice, applied to
// the wrong part, or applied as a reflection. Each body's bounds equal the
// hand-computed box of its part under its placement: exact for planar parts,
// within the STEP writer's tolerance inside and rounding outside for the cone.
func TestAssemblyPlacements(t *testing.T) {
	items := fixture.AssemblyItems(t)
	bodies := decodeAssembly(t, fixture.AssemblySTEP(t))
	require.Len(t, bodies, len(items))

	for i, it := range items {
		t.Run(it.Name, func(t *testing.T) {
			b := bodies[i]
			require.Equal(t, it.Name, b.Name)
			require.Equal(t, "STEP", b.Magic)
			require.False(t, b.Sheet)
			box := b.Mesh.Bounds()
			in := 0.0
			if it.Part == "cone" {
				in = fixture.STEPToleranceMM
			}
			out := vtest.Bound(100, 16)
			requireWithin(t, it.Min, box.Min, in, out, 1)
			requireWithin(t, it.Max, box.Max, in, out, -1)
		})
	}
}

// TestAssemblyColours catches a colour lost, given to the wrong body, or
// invented: the plate is 200,60,60, both blocks (one part) 60,160,80, and the
// cone states none.
func TestAssemblyColours(t *testing.T) {
	items := fixture.AssemblyItems(t)
	bodies := decodeAssembly(t, fixture.AssemblySTEP(t))
	for i, it := range items {
		if it.Color == nil {
			require.Nil(t, bodies[i].Color, it.Name)
			continue
		}
		require.NotNil(t, bodies[i].Color, it.Name)
		require.Equal(t, *it.Color, *bodies[i].Color, it.Name)
	}
}

// TestAssemblyRigid catches a placement that mirrors or scales a part: every
// placed body is closed and has the volume of its part, the cone's from
// the cone's equals the same part read alone, within decad's bounds.
func TestAssemblyRigid(t *testing.T) {
	bodies := decodeAssembly(t, fixture.AssemblySTEP(t))
	want := map[string]float64{
		"block-left": 20 * 10 * 5, "block-right": 20 * 10 * 5,
	}
	for _, b := range bodies {
		require.True(t, b.Mesh.Report().Closed, b.Name)
		vol, bound := meshVolume(t, b.Mesh)
		if w, ok := want[b.Name]; ok {
			require.InDelta(t, w, vol, planarVolumeTol(bound), b.Name)
		}
	}
	// A rigid motion keeps volume: the placed cone matches the same part read alone.
	alone := decodeSTEPOne(t, "cone")
	wantVol, wantBound := meshVolume(t, alone.Mesh)
	vol, bound := meshVolume(t, bodies[3].Mesh)
	require.InDelta(t, wantVol, vol, planarVolumeTol(wantBound+bound))
}

// TestAssemblySharedPart catches two occurrences of one part that share one
// placed mesh: the blocks have equal size and different places.
func TestAssemblySharedPart(t *testing.T) {
	bodies := decodeAssembly(t, fixture.AssemblySTEP(t))
	left, right := bodies[1], bodies[2]
	require.NotSame(t, left.Mesh, right.Mesh)
	require.Equal(t, left.Mesh.Report().Triangles, right.Mesh.Report().Triangles)
	lb, rb := left.Mesh.Bounds(), right.Mesh.Bounds()
	require.Equal(t, r3.Vec{X: 20, Y: 10, Z: 5}, lb.Max.Sub(lb.Min))
	require.Equal(t, lb.Max.Sub(lb.Min), rb.Max.Sub(rb.Min))
	require.NotEqual(t, lb.Min, rb.Min)
}

// TestAssemblyCorpusDecodes catches the committed assembly file no longer
// decoding to its four named bodies inside the manifest's union bounds.
func TestAssemblyCorpusDecodes(t *testing.T) {
	corpus := fixture.Corpus()
	m, err := fixture.ReadManifest(corpus)
	require.NoError(t, err)
	found := 0
	for _, f := range m.Files {
		if !f.Assembly {
			continue
		}
		found++
		data, err := fs.ReadFile(corpus, f.Path)
		require.NoError(t, err)
		bodies := decodeAssembly(t, data)
		require.Len(t, bodies, 4)
		var lo, hi r3.Vec
		for i, b := range bodies {
			box := b.Mesh.Bounds()
			if i == 0 {
				lo, hi = box.Min, box.Max
			}
			lo = r3.Vec{X: min(lo.X, box.Min.X), Y: min(lo.Y, box.Min.Y), Z: min(lo.Z, box.Min.Z)}
			hi = r3.Vec{X: max(hi.X, box.Max.X), Y: max(hi.Y, box.Max.Y), Z: max(hi.Z, box.Max.Z)}
		}
		requireWithin(t, f.Min, lo, load.STEPChordMM, vtest.Bound(100, 16), 1)
		requireWithin(t, f.Max, hi, load.STEPChordMM, vtest.Bound(100, 16), -1)
	}
	require.Equal(t, 1, found)
}

// TestSTEPSingleBodyUnchanged catches the assembly reader changing a plain STEP
// file: one body with no name and no colour whose mesh is decad.ReadSTEP's.
func TestSTEPSingleBodyUnchanged(t *testing.T) {
	for _, name := range []string{"box", "plate-hole", "cavity", "sheet-open"} {
		t.Run(name, func(t *testing.T) {
			data := fixture.STEP(t, name)
			b := decodeOne(t, data, testLimits(chordMM))
			require.Empty(t, b.Name)
			require.Nil(t, b.Color)
			want, err := decad.ReadSTEP(t.Context(), bytes.NewReader(data))
			require.NoError(t, err)
			vtest.RequireSameVertices(t, want.Vertices(), b.Mesh.Vertices())
			vtest.RequireSameTriangles(t, want.Triangles(), b.Mesh.Triangles())
		})
	}
}

// TestAssemblyLimits catches the viewer's limits skipped for an assembly: more
// occurrences than MaxBodies, more decoded mesh than MaxDecodedBytes, and a
// part over MaxTriangles are each refused with no bodies.
func TestAssemblyLimits(t *testing.T) {
	data := fixture.AssemblySTEP(t)

	lim := testLimits(chordMM)
	lim.MaxBodies = 3
	bodies, err := load.Decode(t.Context(), bytes.NewReader(data), lim)
	require.ErrorIs(t, err, load.ErrLimit)
	require.Nil(t, bodies)

	lim = testLimits(chordMM)
	lim.MaxDecodedBytes = 4096
	bodies, err = load.Decode(t.Context(), bytes.NewReader(data), lim)
	require.ErrorIs(t, err, load.ErrLimit)
	require.Nil(t, bodies)

	lim = testLimits(chordMM)
	lim.MaxTriangles = 8
	bodies, err = load.Decode(t.Context(), bytes.NewReader(data), lim)
	require.ErrorIs(t, err, decad.ErrMeshTooLarge)
	require.Nil(t, bodies)
}
