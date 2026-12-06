package session_test

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/session"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// The top-down camera has 1/8 mm per pixel, so pixel (px, py) of the 256 x 128
// viewport is the world point ((px - 128) / 8, (64 - py) / 8) on the top face
// z = 5 of the box.

// distanceSession returns a top-down box session with the distance tool on.
func distanceSession(t testing.TB) *session.Session {
	t.Helper()
	s := boxTopDown(t)
	require.True(t, s.Key(session.KeyEvent{Key: "d", Mods: noMods}))
	require.Equal(t, "distance", s.State().Measure.Tool)
	return s
}

// TestUnverifiedReadoutLabelsAndSheetVolume catches closed sheets shown with volume.
func TestUnverifiedReadoutLabelsAndSheetVolume(t *testing.T) {
	for _, sheet := range []bool{false, true} {
		bodies := decodeFixture(t, "box")
		bodies[0].Magic = load.UnverifiedDisplayMagic
		bodies[0].Sheet = sheet
		s := session.New()
		s.SetViewport(boxTopDown(t).Viewport())
		require.NoError(t, s.Load(t.Context(), bodies, []string{"sample"}))
		s.SetPickMode(session.PickBody)
		clickAt(t, s, r3.Vec{X: 5, Y: 0, Z: 5}, noMods)
		require.Len(t, s.State().Readouts, 1)
		r := s.State().Readouts[0]
		if sheet {
			require.Contains(t, r.Title, "sheet")
		} else {
			require.Contains(t, r.Title, "unverified")
		}
		hasVolume := false
		for _, row := range r.Rows {
			if row.Name == "volume" || row.Name == "mass" {
				hasVolume = true
			}
		}
		require.Equal(t, !sheet, hasVolume)
	}
}

func readout(t testing.TB, s *session.Session, title string) session.Readout {
	t.Helper()
	for _, r := range s.State().Readouts {
		if r.Title == title {
			return r
		}
	}
	require.Failf(t, "no readout", "%q in %v", title, s.State().Readouts)
	return session.Readout{Title: "", Rows: nil}
}

func row(t testing.TB, r session.Readout, name string) session.Row {
	t.Helper()
	for _, x := range r.Rows {
		if x.Name == name {
			return x
		}
	}
	require.Failf(t, "no row", "%q in %v", name, r)
	return session.Row{Name: "", Value: 0, Unit: "", Bound: 0, Source: "", Note: ""}
}

// TestDistanceTool catches a distance measured between the wrong points or with a
// wrong bound: pixels (192, 48) and (216, 16) are the world points (8, 2, 5) and
// (11, 6, 5), a 3-4-5 triangle, so the distance is exactly 5 with dx = 3, dy = 4
// and dz = 0, each within the tessellation bound of the two points (2 x 0.1 mm).
// A third click starts again, the selection never changes, and Escape clears.
func TestDistanceTool(t *testing.T) {
	s := distanceSession(t)
	require.True(t, clickPixel(s, 192, 48, noMods))
	require.Equal(t, [][3]float64{{8, 2, 5}}, s.State().Measure.Points)
	require.Empty(t, s.State().Readouts, "one point measures nothing")
	require.True(t, clickPixel(s, 216, 16, noMods))
	require.Equal(t, [][3]float64{{8, 2, 5}, {11, 6, 5}}, s.State().Measure.Points)
	require.Empty(t, s.Selection())

	r := readout(t, s, "distance")
	require.Equal(t, 5.0, row(t, r, "distance").Value)
	require.Equal(t, 3.0, row(t, r, "dx").Value)
	require.Equal(t, 4.0, row(t, r, "dy").Value)
	require.Equal(t, 0.0, row(t, r, "dz").Value)
	require.Equal(t, 0.2, row(t, r, "distance").Bound)
	require.Equal(t, "points", row(t, r, "distance").Source)
	require.Equal(t, "mm", row(t, r, "distance").Unit)

	require.True(t, clickPixel(s, 192, 48, noMods))
	require.Len(t, s.State().Measure.Points, 1, "a third click starts again")

	clickPixel(s, 216, 16, noMods)
	require.True(t, s.Key(session.KeyEvent{Key: "Escape", Mods: noMods}))
	require.Empty(t, s.State().Measure.Points)

	require.True(t, s.Key(session.KeyEvent{Key: "d", Mods: noMods}))
	require.Equal(t, "off", s.State().Measure.Tool)
	clickPixel(s, 192, 48, noMods)
	require.Len(t, s.Selection(), 1, "with the tool off a click selects")
}

// TestDistanceSnap catches a click near a corner that does not snap to it: a click
// 3 px from the projected corner (0, 0, 5) measures from exactly (0, 0, 5), and a
// click 20 px away does not snap.
func TestDistanceSnap(t *testing.T) {
	s := distanceSession(t)
	cx, cy := 128.0, 64.0 // the corner (0, 0): x = 0 at px 128, y = 0 at row 64
	clickPixel(s, cx+3, cy-2, noMods)
	require.Equal(t, [][3]float64{{0, 0, 5}}, s.State().Measure.Points)

	_ = s.Key(session.KeyEvent{Key: "Escape", Mods: noMods})
	clickPixel(s, cx+20, cy-20, noMods)
	require.Equal(t, [][3]float64{{2.5, 2.5, 5}}, s.State().Measure.Points)

	// A click on nothing takes no point.
	s2 := distanceSession(t)
	require.False(t, clickPixel(s2, 5, 5, noMods))
	require.Empty(t, s2.State().Measure.Points)
}

// TestMeasureOverlay catches a dimension line that is not drawn: two points give
// three marker segments each and the line, 7 segments of 6 vertices, drawn on top
// of the bodies and belonging to no item; one point gives only its markers.
func TestMeasureOverlay(t *testing.T) {
	s := distanceSession(t)
	overlays := func() []drawlist.Call { return s.Frame().Passes[2].Calls }
	require.Empty(t, overlays())

	clickPixel(s, 192, 48, noMods)
	calls := overlays()
	require.Len(t, calls, 1)
	require.Equal(t, 18, calls[0].Count)

	clickPixel(s, 216, 16, noMods)
	calls = overlays()
	require.Len(t, calls, 1)
	c := calls[0]
	require.Equal(t, 42, c.Count)
	require.Equal(t, -1, c.Item)
	require.False(t, c.State.DepthTest)
	require.Equal(t, drawlist.ProgramThickLine, c.State.Program)
	require.Equal(t, float32(3), c.Uniforms.Width)
}

// TestSelectionReadouts catches wrong readings of faces, edges and bodies of the
// box: the top face is 200 mm² and a bottom edge 20 mm, both decad's exact readings of the received face and edge; the
// body has decad's exact 1000 mm³ and 700 mm², its bounds, a mass of 1 g at the
// default 1 g/cm³ and 7.85 g at 7.85 g/cm³, and a centre at (10, 5, 2.5).
func TestSelectionReadouts(t *testing.T) {
	s := newBoxSession(t)
	clickAt(t, s, r3.Vec{X: 10, Y: 5, Z: 5}, noMods)
	face := s.State().Readouts[0]
	require.Equal(t, "area", face.Rows[0].Name)
	require.Equal(t, 200.0, face.Rows[0].Value)
	require.Zero(t, face.Rows[0].Bound)
	require.Equal(t, "decad", face.Rows[0].Source)
	require.Equal(t, "mm²", face.Rows[0].Unit)

	x, y, _, _ := s.Camera().ToPixel(r3.Vec{X: 10, Y: 0, Z: 0}, s.Viewport())
	clickPixel(s, x, y+2, noMods)
	edge := s.State().Readouts[0]
	require.Equal(t, "length", edge.Rows[0].Name)
	require.Equal(t, 20.0, edge.Rows[0].Value)
	require.Equal(t, "decad", edge.Rows[0].Source)

	s.SetPickMode(session.PickBody)
	clickAt(t, s, r3.Vec{X: 10, Y: 5, Z: 5}, noMods)
	body := s.State().Readouts[0]
	require.Equal(t, 1000.0, row(t, body, "volume").Value)
	require.Equal(t, "decad", row(t, body, "volume").Source)
	require.Equal(t, 700.0, row(t, body, "area").Value)
	require.Equal(t, 20.0, row(t, body, "size x").Value)
	require.Equal(t, 1.0, row(t, body, "mass").Value)
	require.InDelta(t, 10, row(t, body, "centre x").Value, vtest.Bound(10, 64))
	require.InDelta(t, 5, row(t, body, "centre y").Value, vtest.Bound(10, 64))
	require.InDelta(t, 2.5, row(t, body, "centre z").Value, vtest.Bound(10, 64))

	_, err := s.Command("density", "7.85")
	require.NoError(t, err)
	require.InDelta(t, 7.85, row(t, s.State().Readouts[0], "mass").Value, vtest.Bound(8, 16))
	for _, bad := range []string{"0", "-1", "x", "Inf", ""} {
		_, err = s.Command("density", bad)
		require.ErrorIs(t, err, session.ErrCommand, "%q", bad)
	}
	for _, bad := range []string{"maybe", ""} {
		_, err = s.Command("measure", bad)
		require.ErrorIs(t, err, session.ErrCommand, "%q", bad)
	}

	text, err := s.StateJSON()
	require.NoError(t, err)
	var st struct {
		Readouts []struct {
			Title string `json:"title"`
		} `json:"readouts"`
		Measure struct {
			Density float64 `json:"density"`
		} `json:"measure"`
	}
	require.NoError(t, json.Unmarshal([]byte(text), &st))
	require.Len(t, st.Readouts, 1)
	require.Equal(t, 7.85, st.Measure.Density)
}

// TestSheetReadout catches a volume reported for an open sheet: the sheet's
// readout has an area and no volume, mass or centre.
func TestSheetReadout(t *testing.T) {
	s := session.New()
	s.SetViewport(boxTopDown(t).Viewport())
	require.NoError(t, s.Load(t.Context(), decodeFixture(t, "sheet-open"), []string{"sheet"}))
	s.SetPickMode(session.PickBody)
	clickAt(t, s, r3.Vec{X: 5, Y: 0, Z: 2.5}, noMods)
	require.Len(t, s.Selection(), 1)
	r := s.State().Readouts[0]
	names := map[string]bool{}
	for _, x := range r.Rows {
		names[x.Name] = true
	}
	require.True(t, names["area"])
	require.False(t, names["volume"] || names["mass"] || names["centre x"])
}

// TestDistanceNoise catches rounding noise shown as a measurement: in a perspective
// top view of the plate, two clicks on its flat top face give rays whose hit points carry noise
// of about 1e-14 mm in z, and the distance reads a dz of exactly 0 while dx and dy
// are the differences of the reported points.
func TestDistanceNoise(t *testing.T) {
	s := session.New()
	s.SetViewport(boxTopDown(t).Viewport())
	require.NoError(t, s.Load(t.Context(), decodeFixture(t, "plate-hole"), nil))
	_, err := s.Command("view", "top")
	require.NoError(t, err)
	_, err = s.Command("measure", "distance")
	require.NoError(t, err)
	clickPixel(s, 100.3, 50.7, noMods)
	clickPixel(s, 140.9, 70.2, noMods)
	pts := s.State().Measure.Points
	require.Len(t, pts, 2)
	require.InDelta(t, 4, pts[0][2], vtest.Bound(4, 32), "both points are on the plate's top face")

	r := readout(t, s, "distance")
	require.Equal(t, 0.0, row(t, r, "dz").Value)
	require.InDelta(t, pts[1][0]-pts[0][0], row(t, r, "dx").Value, vtest.Bound(20, 8))
	require.InDelta(t, pts[1][1]-pts[0][1], row(t, r, "dy").Value, vtest.Bound(20, 8))
	require.InDelta(t, math.Hypot(row(t, r, "dx").Value, row(t, r, "dy").Value), row(t, r, "distance").Value, vtest.Bound(20, 8))
}
