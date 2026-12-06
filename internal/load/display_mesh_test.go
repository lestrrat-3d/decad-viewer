package load_test

import (
	"bytes"
	"slices"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/fixture"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad/bodywire"
	"github.com/lestrrat-3d/units"
	"github.com/stretchr/testify/require"
)

func TestDisplayMeshDecodesHeldGeometry(t *testing.T) {
	source := fixture.Build(t, "cylinder-rotated")
	chord := units.Millimeters(0.2)
	want, err := source.Tessellate(t.Context(), chord)
	require.NoError(t, err)
	var frame bytes.Buffer
	require.NoError(t, bodywire.WriteDisplay(t.Context(), &frame, source, chord))
	bound, err := want.Bound().In(units.Millimeter)
	require.NoError(t, err)
	require.Greater(t, bound, load.MinChordMM)

	lim := testLimits(load.MinChordMM)
	b := decodeOne(t, frame.Bytes(), lim)
	require.Equal(t, load.DisplayMeshMagic, b.Magic)
	require.False(t, b.Sheet)
	require.Nil(t, b.Identity)
	require.Zero(t, b.ChordMM)
	require.Equal(t, load.SenderBound{Present: true, MM: bound}, b.SenderBound)
	require.True(t, slices.Equal(want.Vertices(), b.Mesh.Vertices()), "held vertices changed")
	tris := want.Triangles()
	require.True(t, slices.Equal(tris, b.Mesh.Triangles()), "held triangle indices changed")

	lim.MaxTotalTriangles = len(tris)
	bodies, err := load.Decode(t.Context(), bytes.NewReader(bytes.Repeat(frame.Bytes(), 2)), lim)
	require.ErrorIs(t, err, load.ErrLimit)
	require.Nil(t, bodies)
}
