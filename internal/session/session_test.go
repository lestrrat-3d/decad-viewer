package session_test

import (
	"bytes"
	"context"
	"math"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/fixture"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/decad-viewer/internal/session"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// noMods is the empty modifier set.
var noMods = session.Mods{Shift: false, Ctrl: false, Alt: false, Meta: false}

// mouseEv is a primary-button mouse event with no modifiers.
func mouseEv(kind session.PointerKind, id int, x, y float64) session.PointerEvent {
	return session.PointerEvent{Kind: kind, ID: id, Touch: false, X: x, Y: y, Button: 0, Mods: noMods}
}

// fingerEv is a touch event.
func fingerEv(kind session.PointerKind, id int, x, y float64) session.PointerEvent {
	return session.PointerEvent{Kind: kind, ID: id, Touch: true, X: x, Y: y, Button: 0, Mods: noMods}
}

// wheelEv is a wheel event.
func wheelEv(x, y, dx, dy float64, mode session.WheelMode, scale float64, m session.Mods) session.WheelEvent {
	return session.WheelEvent{X: x, Y: y, DX: dx, DY: dy, Mode: mode, PixelScale: scale, Mods: m}
}

// decodeFixture decodes the named wire fixture.
func decodeFixture(t testing.TB, name string) []load.Body {
	t.Helper()
	bodies, err := load.Decode(t.Context(), bytes.NewReader(fixture.Wire(t, name)), load.DefaultLimits())
	require.NoError(t, err)
	return bodies
}

// newBoxSession returns a session holding the box in a 256 x 128 viewport.
func newBoxSession(t testing.TB) *session.Session {
	t.Helper()
	s := session.New()
	s.SetViewport(scene.Viewport{Width: 256, Height: 128})
	require.NoError(t, s.Load(t.Context(), decodeFixture(t, "box"), []string{"box"}))
	return s
}

// orthoTopDown returns a camera 16 mm above the origin looking down -Z with +Y
// up and half height 8: every value is a power of two, so the expected values
// of the tests below are exact in binary64.
func orthoTopDown() scene.Camera {
	return scene.Camera{
		Projection: scene.Orthographic,
		Eye:        r3.Vec{X: 0, Y: 0, Z: 16}, Target: r3.Vec{X: 0, Y: 0, Z: 0}, Up: r3.Vec{X: 0, Y: 1, Z: 0},
		HalfHeight: 8, FovY: 0, Near: 1, Far: 33,
	}
}

// boxTopDown returns a box session whose camera is orthoTopDown.
func boxTopDown(t testing.TB) *session.Session {
	t.Helper()
	s := newBoxSession(t)
	s.SetCamera(orthoTopDown())
	return s
}

// TestLoadFitsAndKeepsOnFailure catches a failed load that disturbs the shown
// scene, and a load that does not frame what it loaded: the camera targets
// the box centre exactly, and a cancelled load changes nothing.
func TestLoadFitsAndKeepsOnFailure(t *testing.T) {
	s := newBoxSession(t)
	require.Equal(t, 1, s.NumBodies())
	require.Equal(t, r3.Vec{X: 10, Y: 5, Z: 2.5}, s.Camera().Target)
	require.Equal(t, "box", s.Bodies()[0].Name)

	before := s.Camera()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := s.Load(ctx, decodeFixture(t, "plate-hole"), nil)
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, before, s.Camera())
	require.Equal(t, 1, s.NumBodies())

	require.ErrorIs(t, s.Load(t.Context(), nil, nil), session.ErrNoBodies)
}

// TestMouseOrbit catches a drag mapped to the wrong axis or sign: dragging
// 64 px to the right turns the eye azimuth by -64/256 rad about +Z, and keeps
// the eye distance.
func TestMouseOrbit(t *testing.T) {
	s := newBoxSession(t)
	c0 := s.Camera()
	off0 := c0.Eye.Sub(c0.Target)

	require.False(t, s.Pointer(mouseEv(session.PointerDown, 1, 100, 50)))
	require.True(t, s.Pointer(mouseEv(session.PointerMove, 1, 164, 50)))
	require.False(t, s.Pointer(mouseEv(session.PointerUp, 1, 164, 50)))

	c1 := s.Camera()
	off1 := c1.Eye.Sub(c1.Target)
	want := math.Atan2(off0.Y, off0.X) - 64.0/256
	require.InDelta(t, want, math.Atan2(off1.Y, off1.X), vtest.Bound(4, 64))
	require.InDelta(t, off0.Len(), off1.Len(), vtest.Bound(off0.Len(), 64))

	// After the release a move is a hover and changes no camera.
	s.Pointer(mouseEv(session.PointerMove, 1, 10, 10))
	require.Equal(t, c1, s.Camera())
}

// TestMousePan catches a pan with the wrong direction or scale: with shift, and
// with the middle button, a drag of 16 px to the right moves the model 16 px to
// the right, which at 1/8 mm per pixel moves the target 2 mm to -X.
func TestMousePan(t *testing.T) {
	shiftMods := session.Mods{Shift: true, Ctrl: false, Alt: false, Meta: false}
	down := func(button int, m session.Mods) session.PointerEvent {
		return session.PointerEvent{
			Kind: session.PointerDown, ID: 1, Touch: false, X: 100, Y: 50, Button: button, Mods: m,
		}
	}
	for name, down := range map[string]session.PointerEvent{
		"shift":  down(0, shiftMods),
		"middle": down(1, noMods),
		"right":  down(2, noMods),
	} {
		t.Run(name, func(t *testing.T) {
			s := boxTopDown(t)
			s.Pointer(down)
			require.True(t, s.Pointer(mouseEv(session.PointerMove, 1, 116, 50)))
			require.Equal(t, r3.Vec{X: -2, Y: 0, Z: 0}, s.Camera().Target)
			require.Equal(t, 8.0, s.Camera().HalfHeight)
		})
	}
}

// contentAt returns the world point under pixel (x, 64) of the top-down camera
// at the camera's present half height, from the analytic formula.
func contentAt(c scene.Camera, vp scene.Viewport, x float64) (float64, float64) {
	const row = 64
	s := 2 * c.HalfHeight / vp.Height
	return c.Target.X + (x-vp.Width/2)*s, c.Target.Y - (row-vp.Height/2)*s
}

// TestTouchPinch catches a two-finger gesture whose content slips under the
// fingers: after both fingers move apart along the line through them, each
// finger still holds the world point it started on, and the view is twice as
// close.
func TestTouchPinch(t *testing.T) {
	s := boxTopDown(t)
	vp := s.Viewport()
	touch := func(kind session.PointerKind, id int, x, y float64) bool {
		return s.Pointer(fingerEv(kind, id, x, y))
	}
	ax0, ay0 := contentAt(s.Camera(), vp, 100)
	bx0, by0 := contentAt(s.Camera(), vp, 156)

	require.False(t, touch(session.PointerDown, 1, 100, 64))
	require.False(t, touch(session.PointerDown, 2, 156, 64))
	require.True(t, touch(session.PointerMove, 1, 72, 64))
	require.True(t, touch(session.PointerMove, 2, 184, 64))

	require.InDelta(t, 4.0, s.Camera().HalfHeight, vtest.Bound(8, 32))
	ax, ay := contentAt(s.Camera(), vp, 72)
	bx, by := contentAt(s.Camera(), vp, 184)
	require.InDelta(t, ax0, ax, vtest.Bound(16, 64))
	require.InDelta(t, ay0, ay, vtest.Bound(16, 64))
	require.InDelta(t, bx0, bx, vtest.Bound(16, 64))
	require.InDelta(t, by0, by, vtest.Bound(16, 64))

	// Lifting one finger leaves the other as a plain orbit/pan drag source:
	// it does not zoom further.
	touch(session.PointerUp, 2, 184, 64)
	h := s.Camera().HalfHeight
	touch(session.PointerMove, 1, 60, 64)
	require.Equal(t, h, s.Camera().HalfHeight)
}

// TestTouchOneFingerOrbits catches a touch drag that pans or zooms: one finger
// orbits like a primary-button mouse drag.
func TestTouchOneFingerOrbits(t *testing.T) {
	s := newBoxSession(t)
	c0 := s.Camera()
	s.Pointer(fingerEv(session.PointerDown, 7, 10, 10))
	s.Pointer(fingerEv(session.PointerMove, 7, 74, 10))
	c1 := s.Camera()
	require.NotEqual(t, c0.Eye, c1.Eye)
	require.Equal(t, c0.Target, c1.Target)
}

// TestTouchCancel catches a cancelled touch left in the gesture: after a cancel
// the remaining finger drags alone.
func TestTouchCancel(t *testing.T) {
	s := boxTopDown(t)
	s.Pointer(fingerEv(session.PointerDown, 1, 100, 64))
	s.Pointer(fingerEv(session.PointerDown, 2, 156, 64))
	s.Pointer(mouseEv(session.PointerCancel, 2, 0, 0))
	h := s.Camera().HalfHeight
	s.Pointer(fingerEv(session.PointerMove, 1, 40, 64))
	require.Equal(t, h, s.Camera().HalfHeight)
}

// TestWheel catches wrong wheel classification and a zoom that drifts from the
// cursor. The expected camera values are those of the exact orthographic zoom
// in package scene: a wheel notch of -256 at pixel (192, 32) halves the half
// height and moves the target to (4, 2).
func TestWheel(t *testing.T) {
	zoomed := func(t *testing.T, ev session.WheelEvent) {
		t.Helper()
		s := boxTopDown(t)
		require.True(t, s.Wheel(ev))
		require.Equal(t, 4.0, s.Camera().HalfHeight)
		require.Equal(t, r3.Vec{X: 4, Y: 2, Z: 0}, s.Camera().Target)
	}
	t.Run("mouse wheel pixels", func(t *testing.T) {
		zoomed(t, wheelEv(192, 32, 0, -256, session.WheelPixels, 0, noMods))
	})
	t.Run("mouse wheel lines", func(t *testing.T) {
		zoomed(t, wheelEv(192, 32, 0, -16, session.WheelLines, 0, noMods))
	})
	t.Run("ctrl wheel is a pinch", func(t *testing.T) {
		zoomed(t, wheelEv(192, 32, 0, -64, session.WheelPixels, 0, session.Mods{Shift: false, Ctrl: true, Alt: false, Meta: false}))
	})
	t.Run("trackpad scroll pans", func(t *testing.T) {
		s := boxTopDown(t)
		require.True(t, s.Wheel(wheelEv(192, 32, 16, 0, session.WheelPixels, 0, noMods)))
		require.Equal(t, r3.Vec{X: 2, Y: 0, Z: 0}, s.Camera().Target)
		require.Equal(t, 8.0, s.Camera().HalfHeight)

		s = boxTopDown(t)
		require.True(t, s.Wheel(wheelEv(192, 32, 0, 16, session.WheelPixels, 0, noMods)))
		require.Equal(t, r3.Vec{X: 0, Y: -2, Z: 0}, s.Camera().Target)
	})
	t.Run("trackpad scroll scales to framebuffer pixels", func(t *testing.T) {
		s := boxTopDown(t)
		require.True(t, s.Wheel(wheelEv(192, 32, 8, 0, session.WheelPixels, 2, noMods)))
		require.Equal(t, r3.Vec{X: 2, Y: 0, Z: 0}, s.Camera().Target)
	})
	t.Run("non-finite is ignored", func(t *testing.T) {
		s := boxTopDown(t)
		require.False(t, s.Wheel(wheelEv(math.NaN(), 0, 0, 100, session.WheelPixels, 0, noMods)))
		require.False(t, s.Wheel(wheelEv(0, 0, 0, math.Inf(1), session.WheelPixels, 0, noMods)))
		require.Equal(t, orthoTopDown().Target, s.Camera().Target)
	})
}

// TestKeys catches shortcuts bound to the wrong view or action, and keys that
// the browser needs being swallowed.
func TestKeys(t *testing.T) {
	key := func(s *session.Session, k string, m session.Mods) bool {
		return s.Key(session.KeyEvent{Key: k, Mods: m})
	}
	t.Run("presets", func(t *testing.T) {
		for k, want := range map[string]r3.Vec{
			"1": {X: 0, Y: -1, Z: 0}, "2": {X: 0, Y: 1, Z: 0}, "3": {X: -1, Y: 0, Z: 0},
			"4": {X: 1, Y: 0, Z: 0}, "5": {X: 0, Y: 0, Z: 1}, "6": {X: 0, Y: 0, Z: -1},
		} {
			s := newBoxSession(t)
			require.True(t, key(s, k, noMods))
			c := s.Camera()
			dir, ok := c.Eye.Sub(c.Target).Normalize()
			require.True(t, ok)
			require.InDelta(t, 0, dir.Sub(want).Len(), vtest.Bound(1, 8), "key %s", k)
		}
		s := newBoxSession(t)
		fresh := s.Camera()
		require.True(t, key(s, "5", noMods))
		require.True(t, key(s, "7", noMods))
		require.InDelta(t, 0, s.Camera().Eye.Sub(fresh.Eye).Len(), vtest.Bound(100, 16))
	})
	t.Run("fit restores the framing", func(t *testing.T) {
		s := newBoxSession(t)
		fresh := s.Camera()
		s.Wheel(wheelEv(10, 10, 0, 300, session.WheelPixels, 0, noMods))
		require.NotEqual(t, fresh.Eye, s.Camera().Eye)
		require.True(t, key(s, "f", noMods))
		require.InDelta(t, 0, s.Camera().Eye.Sub(fresh.Eye).Len(), vtest.Bound(100, 16))
	})
	t.Run("projection toggles", func(t *testing.T) {
		s := newBoxSession(t)
		require.Equal(t, scene.Perspective, s.Camera().Projection)
		require.True(t, key(s, "p", noMods))
		require.Equal(t, scene.Orthographic, s.Camera().Projection)
		require.True(t, key(s, "p", noMods))
		require.Equal(t, scene.Perspective, s.Camera().Projection)
	})
	t.Run("arrows", func(t *testing.T) {
		s := newBoxSession(t)
		c0 := s.Camera()
		off0 := c0.Eye.Sub(c0.Target)
		require.True(t, key(s, "ArrowRight", noMods))
		off1 := s.Camera().Eye.Sub(s.Camera().Target)
		require.InDelta(t, math.Atan2(off0.Y, off0.X)-math.Pi/12, math.Atan2(off1.Y, off1.X), vtest.Bound(4, 64))

		s = boxTopDown(t)
		require.True(t, key(s, "ArrowRight", session.Mods{Shift: true, Ctrl: false, Alt: false, Meta: false}))
		// The model follows the arrow like a drag: 32 px at 1/8 mm per pixel moves the target 4 mm to -X.
		require.Equal(t, r3.Vec{X: -4, Y: 0, Z: 0}, s.Camera().Target)
	})
	t.Run("zoom keys", func(t *testing.T) {
		s := boxTopDown(t)
		require.True(t, key(s, "+", noMods))
		// One key press is a quarter wheel unit: a factor of 2^-0.25.
		require.InDelta(t, 8*math.Exp2(-0.25), s.Camera().HalfHeight, vtest.Bound(8, 8))
		require.Equal(t, orthoTopDown().Target, s.Camera().Target)
		require.True(t, key(s, "-", noMods))
		require.InDelta(t, 8, s.Camera().HalfHeight, vtest.Bound(8, 16))
	})
	t.Run("browser shortcuts and unknown keys", func(t *testing.T) {
		s := newBoxSession(t)
		before := s.Camera()
		require.False(t, key(s, "f", session.Mods{Shift: false, Ctrl: true, Alt: false, Meta: false}))
		require.False(t, key(s, "1", session.Mods{Shift: false, Ctrl: false, Alt: false, Meta: true}))
		require.False(t, key(s, "5", session.Mods{Shift: false, Ctrl: false, Alt: true, Meta: false}))
		require.False(t, key(s, "x", noMods))
		require.Equal(t, before, s.Camera())
	})
}

// TestCommands catches a command table that disagrees with the shortcuts, and
// unknown commands accepted silently.
func TestCommands(t *testing.T) {
	s := newBoxSession(t)
	_, err := s.Command("view", "top")
	require.NoError(t, err)
	c := s.Camera()
	dir, _ := c.Eye.Sub(c.Target).Normalize()
	require.InDelta(t, 1, dir.Z, vtest.Bound(1, 8))

	_, err = s.Command("projection", "ortho")
	require.NoError(t, err)
	require.Equal(t, scene.Orthographic, s.Camera().Projection)
	_, err = s.Command("projection", "toggle")
	require.NoError(t, err)
	require.Equal(t, scene.Perspective, s.Camera().Projection)

	_, err = s.Command("fit", "")
	require.NoError(t, err)
	_, err = s.Command("zoom", "in")
	require.NoError(t, err)

	for _, bad := range [][2]string{{"view", "sideways"}, {"projection", "x"}, {"zoom", "x"}, {"nope", ""}} {
		before := s.Camera()
		_, err := s.Command(bad[0], bad[1])
		require.ErrorIs(t, err, session.ErrCommand, "%v", bad)
		require.Equal(t, before, s.Camera())
	}

	js, err := s.StateJSON()
	require.NoError(t, err)
	require.JSONEq(t, `{"bodies":[{"name":"box","sheet":false,"format":"DCS1","chordMM":0.1,"triangles":12,"color":"#9fbfdf","visible":true}],`+
		`"projection":"persp","pickMode":"auto","display":"shaded-edges","background":"#102040","selection":[],`+
		`"section":{"on":false,"axis":"x","offset":10,"min":0,"max":20,"flip":false},`+
		`"sectionPlanes":{"current":0,"max":6,"planes":[{"axis":"x","offset":10,"min":0,"max":20,"flip":false,"animate":false}]},`+
		`"sectionReadings":[],`+
		`"explode":{"active":false,"factor":0,"axis":"radial","max":4},`+
		`"measure":{"tool":"off","points":[],"density":1},"readouts":[],`+
		`"history":{"canUndo":false,"canRedo":false,"undo":"","redo":""}}`, js)
}
