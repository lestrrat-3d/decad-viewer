package session_test

import (
	"testing"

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
	require.Equal(t, session.ExplodeInfo{Factor: 0, Axis: "radial", Max: 4}, s.State().Explode)
	home := s.Bounds()

	run(t, s, "explode", "1")
	require.Equal(t, session.ExplodeInfo{Factor: 1, Axis: "radial", Max: 4}, s.State().Explode)
	require.Equal(t, r3.Vec{X: -10, Y: -10, Z: -0.5}, s.Bounds().Min)
	require.Equal(t, r3.Vec{X: 40, Y: 30, Z: 5}, s.Bounds().Max)

	run(t, s, "explode", "99")
	require.Equal(t, 4.0, s.State().Explode.Factor)
	run(t, s, "explode", "-3")
	require.Equal(t, 0.0, s.State().Explode.Factor)
	require.Equal(t, home, s.Bounds())

	run(t, s, "explode", "2")
	run(t, s, "explode-axis", "x")
	require.Equal(t, session.ExplodeInfo{Factor: 2, Axis: "x", Max: 4}, s.State().Explode)
	require.Equal(t, r3.Vec{X: -20, Y: 0, Z: 0}, s.Bounds().Min, "the box moves 20 mm along -x only")

	for _, bad := range [][2]string{{"explode", "NaN"}, {"explode", "+Inf"}, {"explode", "x"}, {"explode-axis", "w"}} {
		_, err := s.Command(bad[0], bad[1])
		require.ErrorIs(t, err, session.ErrCommand, "%v", bad)
	}
	require.Equal(t, session.ExplodeInfo{Factor: 2, Axis: "x", Max: 4}, s.State().Explode)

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

// TestExplodeSection catches a section plane that follows the bodies instead of
// the world: the plane keeping z <= 4 caps the box (z 0 to 5, displaced in the
// plane) and misses the plate (z -0.5 to 3.5), so one body gets stencil calls.
// A click over the displaced box meets the cut inside, which is the cap and
// selects nothing; flipped it selects the kept top.
func TestExplodeSection(t *testing.T) {
	s := twoBodies(t)
	run(t, s, "pickmode", "body")
	run(t, s, "explode", "1")
	run(t, s, "section-axis", "z")
	run(t, s, "section", "on")
	run(t, s, "section-offset", "4")
	require.Equal(t, 3, stencilCalls(s.Frame()))

	require.False(t, clickAt(t, s, boxMoved, noMods), "a click on the cap selects nothing")
	require.Empty(t, s.Selection())

	run(t, s, "section-flip", "")
	require.True(t, clickAt(t, s, boxMoved, noMods))
	require.Equal(t, 0, s.Selection()[0].Body)
	lp, _ := s.LastPick()
	require.Equal(t, boxMoved, lp.Point)

	// Moving the plane over the plate gives it a cap too: keeping z >= 1 cuts
	// both (plate -0.5 to 3.5 and box 0 to 5).
	run(t, s, "section-offset", "1")
	require.Equal(t, 6, stencilCalls(s.Frame()))
}

// TestExplodeMeasure catches measuring in the undisplaced frame: two clicks on
// the displaced box top, 4 mm apart in x, read a distance of 4 at the displaced
// points; changing the explode factor clears the points, which no longer lie on
// the bodies.
func TestExplodeMeasure(t *testing.T) {
	s := twoBodies(t)
	run(t, s, "explode", "1")
	run(t, s, "measure", "distance")
	require.True(t, clickAt(t, s, boxMoved, noMods))
	require.True(t, clickAt(t, s, r3.Vec{X: 4, Y: -5, Z: 5}, noMods))
	pts := s.State().Measure.Points
	require.Equal(t, [][3]float64{{0, -5, 5}, {4, -5, 5}}, pts)
	require.Len(t, s.State().Readouts, 1)
	require.Equal(t, 4.0, s.State().Readouts[0].Rows[0].Value)

	run(t, s, "explode", "0.5")
	require.Empty(t, s.State().Measure.Points)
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
