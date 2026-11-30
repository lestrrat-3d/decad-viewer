package session_test

import (
	"testing"
	"time"

	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
	"github.com/lestrrat-3d/decad-viewer/internal/session"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// run runs a command and fails on error.
func run(t testing.TB, s *session.Session, name, arg string) {
	t.Helper()
	_, err := s.Command(name, arg)
	require.NoError(t, err, "%s %s", name, arg)
}

// The box has centre (10, 5, 2.5) and the plate (20, 15, 2), so the scene centre
// is (20, 15, 2.5). At radial factor 1 the box moves by (-10, -10, 0) to span
// (-10, -10, 0) to (10, 0, 5), and the plate by (0, 0, -0.5). The top-down
// camera has 8 px per mm about the origin, so the displaced box centre (0, -5)
// is pixel (128, 104).
var (
	boxMoved = r3.Vec{X: 0, Y: -5, Z: 5}
)

// meshHash hashes every body's prepared mesh arrays.
func meshHash(s *session.Session) [][32]byte {
	var out [][32]byte
	for _, b := range s.Bodies() {
		m := b.Mesh
		out = append(out, vtest.Hash(m.Positions, m.Normals, m.Indices, m.EdgeSegments,
			[3]float64{m.Origin.X, m.Origin.Y, m.Origin.Z}))
	}
	return out
}

// TestExplodeCommands catches commands that do not reach the state or accept
// bad input: factor and axis show in State, the factor clamps to 0 to 4, bad
// text is ErrCommand and changes nothing, and the scene bounds follow the
// displaced bodies exactly. Mesh data is bit-identical throughout.
func TestExplodeCommands(t *testing.T) {
	s := twoBodies(t)
	before := meshHash(s)
	require.Equal(t, session.ExplodeInfo{Active: false, Factor: 0, Axis: "radial", Max: 4}, s.State().Explode)
	home := s.Bounds()

	run(t, s, "explode", "1")
	require.Equal(t, session.ExplodeInfo{Active: true, Factor: 1, Axis: "radial", Max: 4}, s.State().Explode)
	require.Equal(t, r3.Vec{X: -10, Y: -10, Z: -0.5}, s.Bounds().Min)
	require.Equal(t, r3.Vec{X: 40, Y: 30, Z: 5}, s.Bounds().Max)

	run(t, s, "explode", "99")
	require.Equal(t, 4.0, s.State().Explode.Factor)
	run(t, s, "explode", "-3")
	require.Equal(t, 0.0, s.State().Explode.Factor)
	require.Equal(t, home, s.Bounds())

	run(t, s, "explode", "2")
	run(t, s, "explode-axis", "x")
	require.Equal(t, session.ExplodeInfo{Active: true, Factor: 2, Axis: "x", Max: 4}, s.State().Explode)
	require.Equal(t, r3.Vec{X: -20, Y: 0, Z: 0}, s.Bounds().Min, "the box moves 20 mm along -x only")

	for _, bad := range [][2]string{{"explode", "NaN"}, {"explode", "+Inf"}, {"explode", "x"}, {"explode-axis", "w"}} {
		_, err := s.Command(bad[0], bad[1])
		require.ErrorIs(t, err, session.ErrCommand, "%v", bad)
	}
	require.Equal(t, session.ExplodeInfo{Active: true, Factor: 2, Axis: "x", Max: 4}, s.State().Explode)

	run(t, s, "explode", "0")
	require.Equal(t, home, s.Bounds())
	require.Equal(t, before, meshHash(s), "explode must not change mesh data")
}

// TestExplodeMovesDraw catches an offset that does not reach the draw list:
// the box's model matrix translation moves by the offset and the plate's does
// not at factor 1 along x, and back to the assembled values at factor 0.
func TestExplodeMovesDraw(t *testing.T) {
	s := twoBodies(t)
	translation := func() [2]float32 {
		calls := surfaceCalls(s.Frame())
		return [2]float32{calls[0].Uniforms.MVP[12], calls[1].Uniforms.MVP[12]}
	}
	home := translation()
	run(t, s, "explode-axis", "x")
	run(t, s, "explode", "1")
	got := translation()
	// Box origin x 10 moves to 0 (-10 mm = -10/16 of the half width), the plate
	// is at the scene centre in x and stays.
	require.Equal(t, float32(0), got[0])
	require.Equal(t, home[1], got[1])
	run(t, s, "explode", "0")
	require.Equal(t, home, translation())
}

// TestExplodePick catches picking at the undisplaced place: at factor 1 a
// click on the displaced box selects it and meets its top at the displaced
// world point, the old place selects nothing, and a click is exact through the
// edge snap of the distance tool.
func TestExplodePick(t *testing.T) {
	s := twoBodies(t)
	run(t, s, "pickmode", "body")
	run(t, s, "explode", "1")

	require.True(t, clickAt(t, s, boxMoved, noMods))
	require.Equal(t, []session.Selection{{Kind: session.KindBody, Body: 0, Index: 0}}, s.Selection())
	lp, ok := s.LastPick()
	require.True(t, ok)
	require.Equal(t, boxMoved, lp.Point)

	// (10, 5) is now over nothing: the box left and the plate starts at x 0 but
	// its top is z 3.5 under y 5, so the plate is picked, not the box.
	run(t, s, "clear-selection", "")
	require.True(t, clickAt(t, s, r3.Vec{X: 10, Y: 5, Z: 3.5}, noMods))
	require.Equal(t, 1, s.Selection()[0].Body, "the box is not at its old place")
	lp, _ = s.LastPick()
	require.Equal(t, r3.Vec{X: 10, Y: 5, Z: 3.5}, lp.Point)
}

// TestExplodeFitSelection catches a selection fit that frames the body where it
// was: the box selected at factor 1 is framed at its displaced centre.
func TestExplodeFitSelection(t *testing.T) {
	s := twoBodies(t)
	run(t, s, "pickmode", "body")
	run(t, s, "explode", "1")
	require.True(t, clickAt(t, s, boxMoved, noMods))
	run(t, s, "fit-selection", "")
	require.Equal(t, r3.Vec{X: 0, Y: -5, Z: 2.5}, s.Camera().Target)
}

// rowNames lists the row names of every readout in the state.
func rowNames(s *session.Session) []string {
	var out []string
	for _, r := range s.State().Readouts {
		for _, row := range r.Rows {
			out = append(out, row.Name)
		}
	}
	return out
}

// segmentCalls counts the overlay calls that belong to no item: the measuring
// markers and the dimension line.
func segmentCalls(l drawlist.DrawList) int {
	n := 0
	for _, p := range l.Passes {
		if p.Name != drawlist.PassOverlays {
			continue
		}
		for _, c := range p.Calls {
			if c.Item < 0 {
				n++
			}
		}
	}
	return n
}

// TestExplodeMode catches the mode flag disagreeing with the factor: any factor
// above zero is the mode, the state and the key e leave it, and leaving it
// twice is harmless.
func TestExplodeMode(t *testing.T) {
	s := twoBodies(t)
	require.False(t, s.Exploded())
	run(t, s, "explode", "0.5")
	require.True(t, s.Exploded())
	require.True(t, s.State().Explode.Active)
	require.True(t, s.Key(session.KeyEvent{Key: "e", Mods: noMods}))
	require.False(t, s.Exploded())
	require.False(t, s.State().Explode.Active)
	require.Equal(t, 0.0, s.State().Explode.Factor)
	require.True(t, s.Key(session.KeyEvent{Key: "e", Mods: noMods}))
	require.False(t, s.Exploded())
}

// TestExplodeModeMeasure catches measuring that survives or is lost in the mode.
// Two points 4 mm apart on the box top are measured assembled. In the mode the
// distance readout and the markers are gone, the points are still reported,
// measure commands are refused with ErrExploded, the keys d and Escape leave the
// points alone, and a click selects instead of taking a point. After leaving, the
// same points, the readout (distance 4) and the markers are back.
func TestExplodeModeMeasure(t *testing.T) {
	s := twoBodies(t)
	run(t, s, "measure", "distance")
	require.True(t, clickAt(t, s, r3.Vec{X: 5, Y: 5, Z: 5}, noMods))
	require.True(t, clickAt(t, s, r3.Vec{X: 9, Y: 5, Z: 5}, noMods))
	points := s.State().Measure.Points
	require.Equal(t, [][3]float64{{5, 5, 5}, {9, 5, 5}}, points)
	require.Equal(t, 4.0, s.State().Readouts[0].Rows[0].Value)
	markers := segmentCalls(s.Frame())
	require.Positive(t, markers)

	run(t, s, "explode", "1")
	require.Empty(t, s.State().Readouts, "no distance readout in the mode")
	require.Zero(t, segmentCalls(s.Frame()), "no markers in the mode")
	require.Equal(t, points, s.State().Measure.Points, "the points wait")
	require.Equal(t, "distance", s.State().Measure.Tool)
	for _, arg := range []string{"distance", "off", "clear"} {
		_, err := s.Command("measure", arg)
		require.ErrorIs(t, err, session.ErrCommand, arg)
		require.ErrorIs(t, err, session.ErrExploded, arg)
	}
	run(t, s, "density", "7.85")
	require.True(t, s.Key(session.KeyEvent{Key: "d", Mods: noMods}))
	require.Equal(t, "distance", s.State().Measure.Tool)
	require.True(t, s.Key(session.KeyEvent{Key: "Escape", Mods: noMods}))
	require.Equal(t, points, s.State().Measure.Points)

	run(t, s, "pickmode", "body")
	require.True(t, clickAt(t, s, boxMoved, noMods), "a click selects in the mode")
	require.Len(t, s.Selection(), 1)
	require.Equal(t, points, s.State().Measure.Points, "and takes no point")
	run(t, s, "explode", "0.25")
	require.Equal(t, points, s.State().Measure.Points, "a new factor keeps the points")

	run(t, s, "explode", "0")
	require.Equal(t, points, s.State().Measure.Points)
	require.Equal(t, "distance", s.State().Measure.Tool)
	require.Equal(t, markers, segmentCalls(s.Frame()))
	var distance float64
	for _, r := range s.State().Readouts {
		if r.Title == "distance" {
			distance = r.Rows[0].Value
		}
	}
	require.Equal(t, 4.0, distance)
	run(t, s, "measure", "clear")
	require.Empty(t, s.State().Measure.Points, "measure commands work again")
}

// TestExplodeModeSection catches a section that cuts the exploded scene or is
// lost by it. Two planes (z <= 2.5 and x <= 10, the second swept) are set up. In
// the mode there are no stencil calls, section commands and the key c are refused
// or ignored, nothing is animated, picking sees the uncut scene, and the section
// state reads as it was. After leaving, the planes, their animation and the
// sixteen stencil calls (two bodies, two planes) are back.
func TestExplodeModeSection(t *testing.T) {
	s := twoBodies(t)
	run(t, s, "section-axis", "z")
	run(t, s, "section-offset", "2.5")
	run(t, s, "section-add", "x")
	run(t, s, "section-offset", "10")
	run(t, s, "section-animate", "on")
	run(t, s, "section", "on")
	before := planes(s)
	require.Equal(t, 16, stencilCalls(s.Frame()))

	run(t, s, "explode", "1")
	require.Zero(t, stencilCalls(s.Frame()))
	for _, c := range [][2]string{
		{"section", "off"}, {"section", "toggle"}, {"section-axis", "y"}, {"section-offset", "1"},
		{"section-flip", ""}, {"section-add", "y"}, {"section-remove", "0"}, {"section-select", "0"},
		{"section-animate", "off"},
	} {
		_, err := s.Command(c[0], c[1])
		require.ErrorIs(t, err, session.ErrExploded, "%v", c)
	}
	require.True(t, s.Key(session.KeyEvent{Key: "c", Mods: noMods}))
	require.True(t, s.State().Section.On, "the section is still on, and waits")
	require.Equal(t, before, planes(s))
	require.False(t, s.Animating())
	require.False(t, s.Advance(time.Second))
	require.Equal(t, before, planes(s))

	run(t, s, "pickmode", "body")
	require.True(t, clickAt(t, s, boxMoved, noMods), "the top z = 5 is not cut away in the mode")
	lp, _ := s.LastPick()
	require.Equal(t, boxMoved, lp.Point)

	run(t, s, "explode", "0")
	require.Equal(t, before, planes(s))
	require.Equal(t, 16, stencilCalls(s.Frame()))
	require.True(t, s.Animating())
	require.True(t, s.Advance(time.Second))
	require.NotEqual(t, before.Planes[1].Offset, planes(s).Planes[1].Offset, "the swept plane moves again")
	require.Equal(t, before.Planes[0], planes(s).Planes[0])
}

// TestExplodeModeReadouts catches position readings in the mode: a selected
// body shows its bounds and centre assembled, and in the mode neither, while
// its size, area, volume, mass and inertia stay; a face reading stays.
func TestExplodeModeReadouts(t *testing.T) {
	s := twoBodies(t)
	run(t, s, "pickmode", "body")
	require.True(t, clickAt(t, s, r3.Vec{X: 10, Y: 5, Z: 5}, noMods))
	assembled := rowNames(s)
	require.Contains(t, assembled, "min x")
	require.Contains(t, assembled, "centre x")

	run(t, s, "explode", "1")
	inMode := rowNames(s)
	for _, gone := range []string{"min x", "min y", "min z", "max x", "max y", "max z", "centre x", "centre y", "centre z"} {
		require.NotContains(t, inMode, gone)
	}
	for _, kept := range []string{"size x", "area", "volume", "mass", "inertia xx", "inertia yz"} {
		require.Contains(t, inMode, kept)
	}

	run(t, s, "pickmode", "face")
	require.True(t, clickAt(t, s, boxMoved, noMods))
	require.Equal(t, []string{"area"}, rowNames(s))
	run(t, s, "explode", "0")
	run(t, s, "pickmode", "body")
	require.True(t, clickAt(t, s, r3.Vec{X: 10, Y: 5, Z: 5}, noMods))
	require.Equal(t, assembled, rowNames(s))
}

// TestExplodeModeSavedView documents that the mode is saved: it is the factor,
// so a view saved in the mode restores into the mode, and one saved assembled
// restores out of it. The section is saved as it is, in the mode too.
func TestExplodeModeSavedView(t *testing.T) {
	s := twoBodies(t)
	run(t, s, "section-axis", "z")
	run(t, s, "section", "on")
	run(t, s, "explode", "1")
	saved, err := s.SaveView()
	require.NoError(t, err)

	fresh := twoBodies(t)
	_, err = fresh.RestoreView(saved)
	require.NoError(t, err)
	require.True(t, fresh.Exploded())
	require.True(t, fresh.State().Section.On)
	require.Zero(t, stencilCalls(fresh.Frame()))

	run(t, s, "explode", "0")
	assembled, err := s.SaveView()
	require.NoError(t, err)
	_, err = fresh.RestoreView(assembled)
	require.NoError(t, err)
	require.False(t, fresh.Exploded())
	require.Equal(t, 6, stencilCalls(fresh.Frame()))
}

// TestExplodeSaveRestore catches the factor and axis missing from the saved
// view: a configured session restored into a fresh one gives equal state and
// the same offsets, a second save is the same JSON, a view without the member
// leaves the factor alone, and bad members are refused and change nothing.
func TestExplodeSaveRestore(t *testing.T) {
	s := twoBodies(t)
	run(t, s, "explode-axis", "x")
	run(t, s, "explode", "1.5")
	saved, err := s.SaveView()
	require.NoError(t, err)

	fresh := twoBodies(t)
	warnings, err := fresh.RestoreView(saved)
	require.NoError(t, err)
	require.Empty(t, warnings)
	require.Equal(t, s.State().Explode, fresh.State().Explode)
	require.Equal(t, s.Bounds(), fresh.Bounds())
	again, err := fresh.SaveView()
	require.NoError(t, err)
	require.Equal(t, string(saved), string(again))

	const noExplode = `{"format":"decad-viewer-view","version":1,"camera":{"projection":"ortho","eye":[0,0,16],` +
		`"target":[0,0,0],"up":[0,1,0],"halfHeightMM":8,"fovYDeg":45},"display":"shaded","background":"#102040",` +
		`"pickMode":"auto","section":{"on":false,"axis":"z","offset":0,"flip":false},"bodies":[]}`
	_, err = fresh.RestoreView([]byte(noExplode))
	require.NoError(t, err)
	require.Equal(t, 1.5, fresh.State().Explode.Factor)

	for _, bad := range []string{`{"factor":5,"axis":"x"}`, `{"factor":-1,"axis":"x"}`, `{"factor":1,"axis":"w"}`} {
		text := noExplode[:len(noExplode)-len(`,"bodies":[]}`)] + `,"explode":` + bad + `,"bodies":[]}`
		_, err = fresh.RestoreView([]byte(text))
		require.ErrorIs(t, err, session.ErrView, bad)
		require.Equal(t, 1.5, fresh.State().Explode.Factor, bad)
	}
}

// TestExplodeSurvivesBodyChanges catches offsets that go stale when bodies
// come and go: the offsets follow the new scene centre after an add, and a
// removal leaves the remaining body at its offset for one body (zero).
func TestExplodeSurvivesBodyChanges(t *testing.T) {
	s := newBoxSession(t)
	run(t, s, "explode", "1")
	require.NoError(t, s.Add(t.Context(), decodeFixture(t, "plate-hole"), []string{"plate"}))
	require.Equal(t, r3.Vec{X: -10, Y: -10, Z: -0.5}, s.Bounds().Min, "the box moved after the add")
	s.Remove(1)
	require.Equal(t, drawlist.SolidColor, s.Bodies()[0].Color)
	require.Equal(t, r3.Vec{X: 0, Y: 0, Z: 0}, s.Bounds().Min, "a lone body is at the scene centre and does not move")
}
