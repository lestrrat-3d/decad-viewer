package session_test

import (
	"math"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/session"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// nav builds a Navigation with every field set.
func nav(azimuth, elevation, panX, panY, zoom float64) session.Navigation {
	var n session.Navigation
	n.Azimuth, n.Elevation, n.PanX, n.PanY, n.Zoom = azimuth, elevation, panX, panY, zoom
	return n
}

// TestNavigatePan catches a wrong pan direction or scale from device motion: on
// the top-down orthographic camera (half height 8, +X right, +Y up) a pan of a
// quarter view height right and up moves the content right and up, so the
// camera target moves left and down by 4 mm each, exactly.
func TestNavigatePan(t *testing.T) {
	s := boxTopDown(t)
	before := s.Camera()
	require.True(t, s.Navigate(nav(0, 0, 0.25, 0.25, 0)))
	got := s.Camera()
	require.Equal(t, before.Target.X-4, got.Target.X)
	require.Equal(t, before.Target.Y-4, got.Target.Y)
	require.Equal(t, before.Target.Z, got.Target.Z)
	require.Equal(t, before.Eye.Sub(before.Target), got.Eye.Sub(got.Target), "pan keeps the view direction")
}

// TestNavigateZoom catches a wrong zoom direction or scale: one octave in
// halves the orthographic half height, and one octave out doubles it.
func TestNavigateZoom(t *testing.T) {
	s := boxTopDown(t)
	require.True(t, s.Navigate(nav(0, 0, 0, 0, 1)))
	require.Equal(t, 4.0, s.Camera().HalfHeight)
	require.True(t, s.Navigate(nav(0, 0, 0, 0, -2)))
	require.Equal(t, 16.0, s.Camera().HalfHeight)
}

// TestNavigateOrbit catches a wrong orbit direction or scale, matching the drag
// convention: dragging right (dx = 64 px, 1/4 rad) lowers the azimuth of the eye by
// that angle, so an azimuth step of 1/4 rad gives the same camera.
func TestNavigateOrbit(t *testing.T) {
	drag := newBoxSession(t)
	dev := newBoxSession(t)
	drag.Pointer(mouseEv(session.PointerDown, 1, 100, 60))
	drag.Pointer(mouseEv(session.PointerMove, 1, 164, 60+64))
	drag.Pointer(mouseEv(session.PointerUp, 1, 164, 60+64))
	require.True(t, dev.Navigate(nav(0.25, 0.25, 0, 0, 0)))
	a, b := drag.Camera().Eye, dev.Camera().Eye
	require.InDelta(t, 0, a.Sub(b).Len(), vtest.Bound(a.Len(), 16))
}

// TestNavigateRefusals catches motion that changes nothing being reported, and
// non-finite or huge motion breaking the camera: a zero step returns false and
// leaves the camera alone, NaN and infinite steps keep every coordinate finite.
func TestNavigateRefusals(t *testing.T) {
	s := boxTopDown(t)
	before := s.Camera()
	require.False(t, s.Navigate(nav(0, 0, 0, 0, 0)))
	require.Equal(t, before, s.Camera())
	nan, inf := math.NaN(), math.Inf(1)
	s.Navigate(nav(nan, inf, nan, inf, nan))
	s.Navigate(nav(1e300, -1e300, 1e300, -1e300, 1e300))
	c := s.Camera()
	for _, v := range []r3.Vec{c.Eye, c.Target, c.Up} {
		require.False(t, math.IsNaN(v.X+v.Y+v.Z) || math.IsInf(v.X+v.Y+v.Z, 0))
	}
	require.False(t, math.IsNaN(c.HalfHeight) || math.IsInf(c.HalfHeight, 0))
}
