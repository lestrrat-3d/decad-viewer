package session_test

import (
	"strings"
	"testing"
	"time"

	"github.com/lestrrat-3d/decad-viewer/internal/session"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

func planes(s *session.Session) session.PlanesInfo { return s.State().Planes }

// TestSectionPlaneCommands catches plane management that loses or mixes planes:
// planes add at the middle of their axis and become current, the section
// commands change the current plane only, select and remove keep the current
// plane meaningful, a seventh plane, the last plane's removal and bad indexes
// are refused and change nothing.
func TestSectionPlaneCommands(t *testing.T) {
	s := boxTopDown(t)
	run(t, s, "section-axis", "z")
	run(t, s, "section-offset", "4")
	run(t, s, "section-add", "x")
	run(t, s, "section-flip", "")
	p := planes(s)
	require.Equal(t, 1, p.Current)
	require.Equal(t, 6, p.Max)
	require.Equal(t, []session.PlaneInfo{
		{Axis: "z", Offset: 4, Min: 0, Max: 5, Flip: false, Animate: false},
		{Axis: "x", Offset: 10, Min: 0, Max: 20, Flip: true, Animate: false},
	}, p.Planes)
	require.Equal(t, session.SectionInfo{On: false, Axis: "x", Offset: 10, Min: 0, Max: 20, Flip: true}, s.State().Section,
		"the single-plane view follows the current plane")

	run(t, s, "section-select", "0")
	run(t, s, "section-offset", "1")
	require.Equal(t, []float64{1, 10}, []float64{planes(s).Planes[0].Offset, planes(s).Planes[1].Offset})

	for range 4 {
		run(t, s, "section-add", "y")
	}
	require.Len(t, planes(s).Planes, 6)
	before := planes(s)
	for _, bad := range [][2]string{
		{"section-add", "y"}, {"section-add", "w"}, {"section-select", "6"}, {"section-select", "-1"},
		{"section-select", "x"}, {"section-remove", "6"}, {"section-remove", "x"}, {"section-animate", "maybe"},
	} {
		_, err := s.Command(bad[0], bad[1])
		require.ErrorIs(t, err, session.ErrCommand, "%v", bad)
	}
	require.Equal(t, before, planes(s))

	run(t, s, "section-select", "5")
	run(t, s, "section-remove", "5")
	require.Equal(t, 4, planes(s).Current, "removing the current last plane selects the one before")
	run(t, s, "section-select", "4")
	run(t, s, "section-remove", "0")
	require.Equal(t, 3, planes(s).Current, "removing an earlier plane keeps the same plane current")
	for len(planes(s).Planes) > 1 {
		run(t, s, "section-remove", "0")
	}
	_, err := s.Command("section-remove", "0")
	require.ErrorIs(t, err, session.ErrCommand, "the only plane stays")
	require.Equal(t, 0, planes(s).Current)
}

// TestSectionPlanesDraw catches a draw list that ignores a plane: two planes give
// two stencil rounds of four calls (two counts, a cap, a reset) and a single
// plane keeps its three calls and no reset; off gives none.
func TestSectionPlanesDraw(t *testing.T) {
	s := boxTopDown(t)
	run(t, s, "section-axis", "z")
	run(t, s, "section", "on")
	require.Equal(t, 3, stencilCalls(s.Frame()))
	run(t, s, "section-add", "x")
	require.Equal(t, 8, stencilCalls(s.Frame()))
	run(t, s, "section-add", "y")
	require.Equal(t, 12, stencilCalls(s.Frame()))
	run(t, s, "section", "off")
	require.Zero(t, stencilCalls(s.Frame()))
}

// TestSectionPlanesPick catches picking that follows one plane only. Top down,
// the planes z >= 4 and x <= 10 keep the top face over x <= 10 (pixel (5, 5)
// is (168, 24): the box spans pixels from x = 128) and cut the rest: a click
// over x = 5 selects the top face, over x = 15 the part is cut and the ray finds
// nothing, and without the x plane that click selects the top face.
func TestSectionPlanesPick(t *testing.T) {
	s := boxTopDown(t)
	run(t, s, "section-axis", "z")
	run(t, s, "section-offset", "4")
	run(t, s, "section-flip", "")
	run(t, s, "section", "on")
	run(t, s, "section-add", "x")
	run(t, s, "section-offset", "10")

	require.True(t, clickAt(t, s, r3.Vec{X: 5, Y: 5, Z: 5}, noMods))
	require.Len(t, s.Selection(), 1)
	lp, _ := s.LastPick()
	require.Equal(t, r3.Vec{X: 5, Y: 5, Z: 5}, lp.Point)

	run(t, s, "clear-selection", "")
	require.False(t, clickAt(t, s, r3.Vec{X: 15, Y: 5, Z: 5}, noMods), "cut by the x plane")
	require.Empty(t, s.Selection())

	run(t, s, "section-remove", "1")
	require.True(t, clickAt(t, s, r3.Vec{X: 15, Y: 5, Z: 5}, noMods), "the x plane is gone")

	// A cap click selects nothing: with z <= 2.5 and x <= 10 the ray over x = 5
	// meets the inside of the bottom.
	run(t, s, "clear-selection", "")
	run(t, s, "section-flip", "")
	run(t, s, "section-offset", "2.5")
	run(t, s, "section-add", "x")
	run(t, s, "section-offset", "10")
	require.False(t, clickAt(t, s, r3.Vec{X: 5, Y: 5, Z: 5}, noMods))
	require.Empty(t, s.Selection())
}

// TestSectionAnimation catches a sweep that drifts, jumps or ignores a plane.
// The box spans z 0 to 5, a sweep takes 4 s each way, and every value is dyadic,
// so the offsets are exact: from 0, 1 s moves the plane to 1.25, four steps to
// the top (5), and five to 3.75 on the way down; a negative or zero step does
// nothing, a step over a second counts as a second, an off section or plane
// does not move, and a second plane stands still.
func TestSectionAnimation(t *testing.T) {
	s := boxTopDown(t)
	run(t, s, "section-axis", "z")
	run(t, s, "section-offset", "0")
	run(t, s, "section-add", "x")
	run(t, s, "section-offset", "7")
	run(t, s, "section-select", "0")
	run(t, s, "section", "on")
	offset := func(i int) float64 { return planes(s).Planes[i].Offset }

	require.False(t, s.Animating())
	require.False(t, s.Advance(time.Second), "nothing animates yet")
	run(t, s, "section-animate", "on")
	require.True(t, s.Animating())
	require.True(t, planes(s).Planes[0].Animate)

	require.True(t, s.Advance(time.Second))
	require.Equal(t, 1.25, offset(0))
	for range 3 {
		require.True(t, s.Advance(time.Second))
	}
	require.Equal(t, 5.0, offset(0))
	require.True(t, s.Advance(time.Second))
	require.Equal(t, 3.75, offset(0), "the sweep turns round at the top")
	require.Equal(t, 7.0, offset(1))

	require.False(t, s.Advance(0))
	require.False(t, s.Advance(-time.Second))
	require.Equal(t, 3.75, offset(0))
	require.True(t, s.Advance(time.Hour))
	require.Equal(t, 2.5, offset(0), "a long gap counts as one second")

	for range 2 {
		require.True(t, s.Advance(time.Second))
	}
	require.Equal(t, 0.0, offset(0), "bottom of the sweep")
	require.True(t, s.Advance(time.Second))
	require.Equal(t, 1.25, offset(0), "and up again")

	run(t, s, "section-offset", "2.5")
	require.True(t, s.Advance(time.Second))
	require.Equal(t, 3.75, offset(0), "setting the offset moves the sweep, which goes on up")

	run(t, s, "section", "off")
	require.False(t, s.Animating())
	require.False(t, s.Advance(time.Second))
	require.Equal(t, 3.75, offset(0))
	run(t, s, "section", "on")
	run(t, s, "section-animate", "off")
	require.False(t, s.Animating())
	require.False(t, s.Advance(time.Second))
	require.Equal(t, 3.75, offset(0))
	run(t, s, "section-animate", "toggle")
	require.True(t, planes(s).Planes[0].Animate)
}

// TestSectionAnimationFollowsBounds catches a sweep range that is the assembled
// bounds when the scene is exploded: the range along x grows to the displaced
// bodies, and the plane sweeps through all of it.
func TestSectionAnimationFollowsBounds(t *testing.T) {
	s := twoBodies(t)
	run(t, s, "explode", "1")
	run(t, s, "section-axis", "x")
	run(t, s, "section-offset", "-10")
	run(t, s, "section", "on")
	run(t, s, "section-animate", "on")
	require.Equal(t, -10.0, planes(s).Planes[0].Min)
	require.Equal(t, 40.0, planes(s).Planes[0].Max)
	require.True(t, s.Advance(time.Second))
	require.Equal(t, 2.5, planes(s).Planes[0].Offset, "a quarter of -10 to 40 from the bottom")
}

// TestSectionPlanesSaveRestore catches planes lost in a saved view: three planes
// with a flip and an animation come back equal in a fresh session, the second
// save is the same JSON, a view with the first plane only leaves one plane, and
// a view with too many planes, an unknown axis or a non-finite offset is
// refused and changes nothing.
func TestSectionPlanesSaveRestore(t *testing.T) {
	s := boxTopDown(t)
	run(t, s, "section-axis", "z")
	run(t, s, "section-offset", "4")
	run(t, s, "section-flip", "")
	run(t, s, "section-add", "x")
	run(t, s, "section-offset", "10")
	run(t, s, "section-animate", "on")
	run(t, s, "section-add", "y")
	run(t, s, "section", "on")
	saved, err := s.SaveView()
	require.NoError(t, err)

	fresh := boxTopDown(t)
	_, err = fresh.RestoreView(saved)
	require.NoError(t, err)
	require.Equal(t, planes(s).Planes, planes(fresh).Planes)
	require.Equal(t, 0, planes(fresh).Current)
	require.True(t, fresh.State().Section.On)
	again, err := fresh.SaveView()
	require.NoError(t, err)
	require.Equal(t, string(saved), string(again))
	require.True(t, fresh.Animating(), "the animation comes back")

	unknown := strings.Replace(string(saved), `"planes":`, `"unused":`, 1)
	_, err = fresh.RestoreView([]byte(unknown))
	require.ErrorIs(t, err, session.ErrView, "an unknown member is refused")

	extra := `{"axis": "x", "offset": 1, "flip": false}`
	many := strings.Repeat(extra+",", 6) + extra
	for name, plane := range map[string]string{
		"too many planes": many, "unknown axis": `{"axis": "w", "offset": 1, "flip": false}`,
		"offset too large": `{"axis": "x", "offset": 1e999, "flip": false}`,
	} {
		text := strings.Replace(string(saved), `"planes": [`, `"planes": [`+plane+`,`, 1)
		if name == "too many planes" {
			text = strings.Replace(string(saved), `"planes": [`, `"planes": [`+many+`,`, 1)
		}
		_, err = fresh.RestoreView([]byte(text))
		require.Error(t, err, name)
		require.Equal(t, planes(s).Planes, planes(fresh).Planes, name)
	}

	onePlane := `{"format":"decad-viewer-view","version":1,"camera":{"projection":"ortho","eye":[0,0,16],` +
		`"target":[0,0,0],"up":[0,1,0],"halfHeightMM":8,"fovYDeg":45},"display":"shaded","background":"#102040",` +
		`"pickMode":"auto","section":{"on":true,"axis":"y","offset":3,"flip":true},"bodies":[]}`
	_, err = fresh.RestoreView([]byte(onePlane))
	require.NoError(t, err)
	require.Equal(t, []session.PlaneInfo{{Axis: "y", Offset: 3, Min: 0, Max: 10, Flip: true, Animate: false}}, planes(fresh).Planes)
}
