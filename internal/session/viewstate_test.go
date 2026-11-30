package session_test

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/decad-viewer/internal/session"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// configured returns a two-body session with every saved setting changed.
func configured(t testing.TB) *session.Session {
	t.Helper()
	s := twoBodies(t)
	s.Wheel(wheelEv(10, 10, 0, 237, session.WheelPixels, 0, noMods))
	s.Pointer(mouseEv(session.PointerDown, 1, 40, 40))
	s.Pointer(mouseEv(session.PointerMove, 1, 71, 63))
	s.Pointer(mouseEv(session.PointerUp, 1, 71, 63))
	for _, c := range [][2]string{
		{"display", "hidden-line"}, {"background", "#e0e0e0"}, {"body-color", "1 #12ab34"}, {"body-visible", "0 0"},
		{"pickmode", "face"}, {"section-axis", "y"}, {cmdSectionOffset, "7.25"}, {"section-flip", ""}, {"section", "on"},
		{"projection", "ortho"},
	} {
		_, err := s.Command(c[0], c[1])
		require.NoError(t, err)
	}
	return s
}

// TestSaveRestoreRoundTrip catches state that a save loses or a restore
// rounds: a session with a moved camera, every display setting, a section
// and per-body appearance is saved, a fresh session with the same bodies
// restores it, and the camera is bit for bit the same and every setting equal.
func TestSaveRestoreRoundTrip(t *testing.T) {
	src := configured(t)
	data, err := src.SaveView()
	require.NoError(t, err)

	dst := twoBodies(t)
	warnings, err := dst.RestoreView(data)
	require.NoError(t, err)
	require.Empty(t, warnings)

	require.Equal(t, src.Camera().Eye, dst.Camera().Eye)
	require.Equal(t, src.Camera().Target, dst.Camera().Target)
	require.Equal(t, src.Camera().Up, dst.Camera().Up)
	require.Equal(t, src.Camera().HalfHeight, dst.Camera().HalfHeight)
	require.Equal(t, src.Camera().Projection, dst.Camera().Projection)
	require.InDelta(t, src.Camera().FovY, dst.Camera().FovY, vtest.Bound(src.Camera().FovY, 8))
	require.Equal(t, src.Display(), dst.Display())
	require.Equal(t, src.Background(), dst.Background())
	require.Equal(t, src.State().Section, dst.State().Section)
	require.Equal(t, src.State().PickMode, dst.State().PickMode)
	for i := range 2 {
		require.Equal(t, src.Bodies()[i].Visible, dst.Bodies()[i].Visible)
		require.Equal(t, session.HexColor(src.Bodies()[i].Color), session.HexColor(dst.Bodies()[i].Color))
	}

	// A second save of the restored view is the same text.
	again, err := dst.SaveView()
	require.NoError(t, err)
	require.JSONEq(t, string(data), string(again))
}

// handView is a saved view written by hand: an orthographic front view of the
// box with the section on z at 2.5, the first body red and hidden.
const handView = `{
  "format": "decad-viewer-view", "version": 1,
  "camera": {"projection": "ortho", "eye": [10, -64, 2.5], "target": [10, 0, 2.5], "up": [0, 0, 1],
             "halfHeightMM": 16, "fovYDeg": 45},
  "display": "wireframe", "background": "#ffffff", "pickMode": "edge",
  "section": {"on": true, "axis": "z", "offset": 2.5, "flip": true},
  "bodies": [{"name": "box", "visible": false, "color": "#ff0000"}, {"name": "ghost", "visible": true, "color": "#00ff00"}]
}`

// TestRestoreHandWritten catches a restore that depends on this program's own
// writer: a view written by hand sets exactly the camera, modes, section and
// body appearance it names, and a body it names that is not loaded is a warning.
func TestRestoreHandWritten(t *testing.T) {
	s := newBoxSession(t)
	warnings, err := s.RestoreView([]byte(handView))
	require.NoError(t, err)
	require.Equal(t, []string{`no loaded body named "ghost"`}, warnings)

	c := s.Camera()
	require.Equal(t, scene.Orthographic, c.Projection)
	require.Equal(t, r3.Vec{X: 10, Y: -64, Z: 2.5}, c.Eye)
	require.Equal(t, r3.Vec{X: 10, Y: 0, Z: 2.5}, c.Target)
	require.Equal(t, 16.0, c.HalfHeight)
	require.Equal(t, drawlist.DisplayWireframe, s.Display())
	require.Equal(t, [4]float32{1, 1, 1, 1}, s.Background())
	require.Equal(t, "edge", s.State().PickMode)
	require.Equal(t, session.SectionInfo{On: true, Axis: "z", Offset: 2.5, Min: 0, Max: 5, Flip: true}, s.State().Section)
	require.False(t, s.Bodies()[0].Visible)
	require.Equal(t, [4]float32{1, 0, 0, 1}, s.Bodies()[0].Color)
}

// TestRestoreRejects catches a hostile or broken saved view being applied: each
// text is refused with ErrView and the session, camera included, is unchanged.
func TestRestoreRejects(t *testing.T) {
	mutate := func(from, to string) string { return strings.Replace(handView, from, to, 1) }
	cases := map[string]string{
		"not json":              "not json",
		"empty":                 "",
		"trailing text":         handView + " 1",
		"wrong format":          mutate(`"decad-viewer-view"`, `"other"`),
		"wrong version":         mutate(`"version": 1`, `"version": 2`),
		"unknown projection":    mutate(`"ortho"`, `"fisheye"`),
		"eye at target":         mutate(`"eye": [10, -64, 2.5]`, `"eye": [10, 0, 2.5]`),
		"up along view":         mutate(`"up": [0, 0, 1]`, `"up": [0, 1, 0]`),
		"zero half height":      mutate(`"halfHeightMM": 16`, `"halfHeightMM": 0`),
		"huge eye":              mutate(`"eye": [10, -64, 2.5]`, `"eye": [10, -1e300, 2.5]`),
		"number overflow":       mutate(`"halfHeightMM": 16`, `"halfHeightMM": 1e999`),
		"unknown member":        mutate(`"display": "wireframe"`, `"display": "wireframe", "shininess": 3`),
		"unknown display":       mutate(`"wireframe"`, `"x-ray"`),
		"bad background":        mutate(`"#ffffff"`, `"white"`),
		"unknown pick mode":     mutate(`"edge"`, `"vertex"`),
		"unknown axis":          mutate(`"axis": "z"`, `"axis": "w"`),
		"bad body colour":       mutate(`"#ff0000"`, `"red"`),
		"string for number":     mutate(`"halfHeightMM": 16`, `"halfHeightMM": "16"`),
		"null camera member":    mutate(`"eye": [10, -64, 2.5]`, `"eye": [10, -64]`),
		"fov out of range":      strings.Replace(mutate(`"ortho"`, `"persp"`), `"fovYDeg": 45`, `"fovYDeg": 180`, 1),
		"over the size limit":   handView + strings.Repeat(" ", session.MaxViewBytes),
		"section offset in str": mutate(`"offset": 2.5`, `"offset": "2.5"`),
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			s := configured(t)
			before := s.Camera()
			stateBefore, err := s.StateJSON()
			require.NoError(t, err)
			_, err = s.RestoreView([]byte(text))
			require.ErrorIs(t, err, session.ErrView)
			require.Equal(t, before, s.Camera())
			stateAfter, err := s.StateJSON()
			require.NoError(t, err)
			require.JSONEq(t, stateBefore, stateAfter)
		})
	}
}

// TestRestoreClampsSection catches a section offset outside the scene: it is
// clamped to the bounds along the axis like the section-offset command.
func TestRestoreClampsSection(t *testing.T) {
	s := newBoxSession(t)
	_, err := s.RestoreView([]byte(strings.Replace(handView, `"offset": 2.5`, `"offset": 99`, 1)))
	require.NoError(t, err)
	require.Equal(t, 5.0, s.State().Section.Offset)
}

// TestViewCommands catches commands that disagree with the methods: save-view
// returns JSON a restore-view accepts, which reports no warnings, and a bad
// restore is a command error.
func TestViewCommands(t *testing.T) {
	s := configured(t)
	text, err := s.Command("save-view", "")
	require.NoError(t, err)
	require.True(t, json.Valid([]byte(text)))

	other := twoBodies(t)
	out, err := other.Command("restore-view", text)
	require.NoError(t, err)
	require.JSONEq(t, `{"warnings":[]}`, out)

	_, err = other.Command("restore-view", "{}")
	require.ErrorIs(t, err, session.ErrView)
}

// TestSaveEmptySession catches a save that fails before anything is loaded: the
// section offset is unset then.
func TestSaveEmptySession(t *testing.T) {
	data, err := session.New().SaveView()
	require.NoError(t, err)
	var f struct {
		Section struct {
			Offset float64 `json:"offset"`
		} `json:"section"`
		Bodies []json.RawMessage `json:"bodies"`
	}
	require.NoError(t, json.Unmarshal(data, &f))
	require.Equal(t, 0.0, f.Section.Offset)
	require.Empty(t, f.Bodies)
	require.False(t, math.IsNaN(f.Section.Offset))
}

// FuzzRestoreView catches a saved view that crashes the restore or leaves the
// camera unusable: any text is refused or applied, never panics, and the camera
// afterwards is finite with an orthonormal basis.
func FuzzRestoreView(f *testing.F) {
	f.Add([]byte(handView))
	f.Add([]byte(`{}`))
	f.Add([]byte(strings.Replace(handView, `"eye": [10, -64, 2.5]`, `"eye": [1e300, -1e300, 2.5]`, 1)))
	src := configured(f)
	saved, err := src.SaveView()
	require.NoError(f, err)
	f.Add(saved)
	f.Fuzz(func(t *testing.T, data []byte) {
		s := twoBodies(t)
		_, _ = s.RestoreView(data)
		c := s.Camera()
		for _, v := range []float64{
			c.Eye.X, c.Eye.Y, c.Eye.Z, c.Target.X, c.Target.Y, c.Target.Z, c.Up.X, c.Up.Y, c.Up.Z,
			c.HalfHeight, c.FovY, c.Near, c.Far,
		} {
			require.False(t, math.IsNaN(v) || math.IsInf(v, 0))
		}
		_, _, _, ok := c.Basis()
		require.True(t, ok)
		_ = s.Frame()
		_, err := s.SaveView()
		require.NoError(t, err)
	})
}
