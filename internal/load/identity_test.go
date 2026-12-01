package load_test

import (
	"bytes"
	"io/fs"
	"testing"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/fixture"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/decad/bodywire"
	"github.com/lestrrat-3d/units"
	"github.com/stretchr/testify/require"
)

// TestIdentityCounts catches identity lost or invented between decad and the
// body: the rounded box has ten faces (six planes and four cylinders) and 24
// edges whether it arrives as a wire frame or as a STEP file; every mesh
// triangle names a face, and every edge lists vertices of the mesh.
func TestIdentityCounts(t *testing.T) {
	cases := map[string][]byte{
		"wire": fixture.Wire(t, "rounded-box"),
		"step": fixture.STEP(t, "rounded-box"),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			b := decodeOne(t, data, testLimits(chordMM))
			id := b.Identity
			require.NotNil(t, id)
			require.Len(t, id.Faces, 10)
			require.Len(t, id.Edges, 24)
			require.Len(t, id.TriFace, b.Mesh.Report().Triangles)
			kinds := map[decad.SurfaceKind]int{}
			for _, f := range id.Faces {
				kinds[f.Kind()]++
			}
			require.Equal(t, map[decad.SurfaceKind]int{decad.KindPlane: 6, decad.KindCylinder: 4}, kinds)
			used := map[int32]bool{}
			for _, f := range id.TriFace {
				used[f] = true
			}
			require.Len(t, used, 10)
			for _, run := range id.EdgeVerts {
				require.GreaterOrEqual(t, len(run), 2)
				for _, v := range run {
					require.Less(t, v, b.Mesh.Report().Vertices)
				}
			}
		})
	}
}

// TestIdentityMeshUnchanged catches identity changing the mesh: the body's mesh
// has the triangles, as a multiset keyed by vertex coordinates, of decad's
// plain Tessellate of the same frame at the same chord.
func TestIdentityMeshUnchanged(t *testing.T) {
	for _, name := range []string{"box", "rounded-box", "sheet-open"} {
		t.Run(name, func(t *testing.T) {
			data := fixture.Wire(t, name)
			b := decodeOne(t, data, testLimits(chordMM))
			wire, err := bodywire.Read(t.Context(), bytes.NewReader(data))
			require.NoError(t, err)
			want, err := wire.Tessellate(t.Context(), units.Millimeters(chordMM))
			require.NoError(t, err)
			vtest.RequireSameTriangleSet(t, want.Vertices(), want.Triangles(), b.Mesh.Vertices(), b.Mesh.Triangles())
		})
	}
}

// TestIdentitySheet catches a sheet frame whose groups are lost or merged: the
// DCS4 sheet of two walls, 20 x 5 and 10 x 5 mm, has two faceted faces, and
// its legacy DCS3 frame states none.
func TestIdentitySheet(t *testing.T) {
	b := decodeOne(t, fixture.Wire(t, "sheet-open"), testLimits(chordMM))
	require.Equal(t, "DCS4", b.Magic)
	require.NotNil(t, b.Identity)
	require.Len(t, b.Identity.Faces, 2)
	var areas []float64
	for _, f := range b.Identity.Faces {
		require.Equal(t, decad.KindFaceted, f.Kind())
		a, err := f.Area(t.Context())
		require.NoError(t, err)
		areas = append(areas, mmSquared(t, a.Value))
	}
	require.ElementsMatch(t, []float64{100, 50}, areas)

	legacy, err := fs.ReadFile(fixture.Corpus(), "compat/v0.0.0-20261130235220-3fe5b4315942/sheet-open.dcs")
	require.NoError(t, err)
	old := decodeOne(t, legacy, testLimits(chordMM))
	require.Equal(t, "DCS3", old.Magic)
	require.Nil(t, old.Identity, "a legacy sheet frame carries no faces")
}

// TestIdentityAssemblyFallback catches an assembly read as one body or given
// identity decad does not state: the four parts of the assembly file arrive as
// four bodies with no identity.
func TestIdentityAssemblyFallback(t *testing.T) {
	data, err := fs.ReadFile(fixture.Corpus(), "current/assembly.step")
	require.NoError(t, err)
	bodies := decodeAssembly(t, data)
	require.Len(t, bodies, 4)
	for _, b := range bodies {
		require.Nil(t, b.Identity)
	}
}
