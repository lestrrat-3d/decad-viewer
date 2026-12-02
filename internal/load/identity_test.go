package load_test

import (
	"bytes"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/fixture"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/decad/bodywire"
	"github.com/lestrrat-3d/decad/export"
	"github.com/lestrrat-3d/r3"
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

// TestAssemblyIdentity checks identities and placed geometry through the real
// STEP assembly writer and viewer load path.
func TestAssemblyIdentity(t *testing.T) {
	data := fixture.AssemblySTEP(t)
	bodies := decodeAssembly(t, data)
	require.Len(t, bodies, 4)
	for _, b := range bodies {
		require.NotNil(t, b.Identity, b.Name)
		require.Len(t, b.Identity.TriFace, b.Mesh.Report().Triangles)
	}
	for _, b := range bodies[1:3] {
		require.Len(t, b.Identity.Faces, 6)
		require.Len(t, b.Identity.Edges, 12)
		var areas []float64
		for _, face := range b.Identity.Faces {
			require.Equal(t, decad.KindPlane, face.Kind())
			a, err := face.Area(t.Context())
			require.NoError(t, err)
			areas = append(areas, mmSquared(t, a.Value))
		}
		slices.Sort(areas)
		require.Equal(t, []float64{50, 50, 100, 100, 200, 200}, areas)
	}
	for _, chain := range bodies[2].Identity.EdgeVerts {
		require.GreaterOrEqual(t, len(chain), 2)
		for _, index := range chain {
			v := bodies[2].Mesh.Vertices()[index]
			require.GreaterOrEqual(t, v.X, 20.0)
			require.LessOrEqual(t, v.X, 40.0)
			require.GreaterOrEqual(t, v.Y, 20.0)
			require.LessOrEqual(t, v.Y, 30.0)
			require.GreaterOrEqual(t, v.Z, 4.0)
			require.LessOrEqual(t, v.Z, 9.0)
			fixed := 0
			for _, onBoundary := range []bool{v.X == 20 || v.X == 40, v.Y == 20 || v.Y == 30, v.Z == 4 || v.Z == 9} {
				if onBoundary {
					fixed++
				}
			}
			require.GreaterOrEqual(t, fixed, 2)
		}
	}
	want, err := decad.ReadSTEPAssembly(t.Context(), bytes.NewReader(data))
	require.NoError(t, err)
	for i, occurrence := range want.Occurrences {
		vertices := occurrence.Product.Mesh.Vertices()
		for j, v := range vertices {
			vertices[j] = occurrence.Placement.Apply(v)
		}
		vtest.RequireSameVertices(t, vertices, bodies[i].Mesh.Vertices())
		vtest.RequireSameTriangles(t, occurrence.Product.Mesh.Triangles(), bodies[i].Mesh.Triangles())
	}
}

// TestSTEPIdentityRefusal checks that an invalid LINE entity the mesh reader
// does not inspect is refused by the received-identity path without fallback.
func TestSTEPIdentityRefusal(t *testing.T) {
	for name, source := range map[string][]byte{
		"single": fixture.STEP(t, "box"), "assembly": fixture.AssemblySTEP(t),
	} {
		t.Run(name, func(t *testing.T) {
			line := regexp.MustCompile(`(?m)(#\d+=)LINE\([^;]*\);`)
			data := line.ReplaceAllStringFunc(string(source), func(s string) string {
				return line.ReplaceAllString(s, `${1}LINE();`)
			})
			require.NotEqual(t, string(source), data)
			mesh, err := decad.ReadSTEPAssembly(t.Context(), strings.NewReader(data))
			require.NoError(t, err)
			require.NotEmpty(t, mesh.Occurrences)
			_, err = bodywire.ReadSTEPAssembly(t.Context(), strings.NewReader(data))
			require.ErrorIs(t, err, decad.ErrMalformedMesh)
			bodies, err := load.Decode(t.Context(), strings.NewReader(data), testLimits(chordMM))
			require.ErrorIs(t, err, decad.ErrMalformedMesh)
			require.Nil(t, bodies)
		})
	}
}

// TestSTEPInputLimitDoesNotLimitMesh checks that the input byte ceiling does
// not reject a finer mesh whose decoded size remains within its own limit.
func TestSTEPInputLimitDoesNotLimitMesh(t *testing.T) {
	plate := fixture.Build(t, "plate-hole")
	var assembly bytes.Buffer
	require.NoError(t, export.STEPItems(t.Context(), &assembly, []export.STEPItem{
		{Name: "plate", Body: plate, Placement: r3.Identity(), Tolerance: units.Value{}, Color: nil},
	}, units.Millimeters(fixture.STEPToleranceMM), export.WithSTEPName("assembly"),
		export.WithSTEPAuthor("test"), export.WithSTEPOrganization("test")))
	for name, data := range map[string][]byte{
		"single": fixture.STEP(t, "plate-hole"), "assembly": assembly.Bytes(),
	} {
		t.Run(name, func(t *testing.T) {
			lim := load.DefaultLimits()
			lim.MaxInputBytes = int64(len(data))
			lim.STEPChord = load.MinChordMM
			bodies, err := load.Decode(t.Context(), bytes.NewReader(data), lim)
			require.NoError(t, err)
			require.NotEmpty(t, bodies)
			require.Greater(t, bodies[0].Mesh.Report().Triangles*48, len(data))
		})
	}
}
