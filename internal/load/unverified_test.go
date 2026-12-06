package load_test

import (
	"bytes"
	"testing"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/fixture"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad/bodywire"
	"github.com/lestrrat-3d/sketch"
	"github.com/lestrrat-3d/units"
	"github.com/stretchr/testify/require"
)

// TestUnverifiedDisplayLoads catches a DCS6 frame rejected by the viewer.
func TestUnverifiedDisplayLoads(t *testing.T) {
	var frame bytes.Buffer
	err := bodywire.WriteDisplay(t.Context(), &frame, fixture.Build(t, "box"), units.Millimeters(0.1), bodywire.WithUnverifiedDisplay())
	require.NoError(t, err)
	require.Equal(t, "DCS6", string(frame.Bytes()[:4]))
	wire, err := bodywire.Read(t.Context(), bytes.NewReader(frame.Bytes()))
	require.NoError(t, err)
	require.True(t, wire.IsUnverified())
	require.False(t, wire.IsSheet())
	bodies, err := load.Decode(t.Context(), &frame, load.DefaultLimits())
	require.NoError(t, err)
	require.Len(t, bodies, 1)
	require.Positive(t, bodies[0].Mesh.Report().Triangles)
	require.Zero(t, bodies[0].ChordMM)
}

// TestUnverifiedPatchedSheetLoads passes a closed sheet through the real writer and loader.
func TestUnverifiedPatchedSheetLoads(t *testing.T) {
	w := sketch.NewWorld()
	s, err := w.CreateSketch(w.XY())
	require.NoError(t, err)
	rect := s.CreateRectangle(0, 0, 20, 10)
	s.Fix(rect.A)
	_, err = s.Solve(t.Context())
	require.NoError(t, err)
	sheet, err := decad.PatchProfile(decad.New(), s, s.Profiles()[0]).Do(t.Context())
	require.NoError(t, err)
	sheet, err = decad.PatchEdges(sheet, decad.Edges(decad.Free()).Exactly(4)).Do(t.Context())
	require.NoError(t, err)
	_, err = sheet.Tessellate(t.Context(), units.Millimeters(0.1), decad.WithVerification(decad.VerifyAll))
	require.Error(t, err)
	var frame bytes.Buffer
	require.NoError(t, bodywire.WriteDisplay(t.Context(), &frame, sheet, units.Millimeters(0.1), bodywire.WithUnverifiedDisplay()))
	require.Equal(t, "DCS6", string(frame.Bytes()[:4]))
	wire, err := bodywire.Read(t.Context(), bytes.NewReader(frame.Bytes()))
	require.NoError(t, err)
	require.True(t, wire.IsUnverified())
	require.True(t, wire.IsSheet())
	bodies, err := load.Decode(t.Context(), &frame, load.DefaultLimits())
	require.NoError(t, err)
	require.Len(t, bodies, 1)
	require.True(t, bodies[0].Sheet)
	require.Positive(t, bodies[0].Mesh.Report().Triangles)
	require.Zero(t, bodies[0].ChordMM)
}
