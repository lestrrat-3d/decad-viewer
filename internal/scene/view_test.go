package scene_test

import (
	"math"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// planeHit returns the point where the ray through pixel (x, y) meets the
// plane through the camera target perpendicular to the view direction.
func planeHit(t *testing.T, c scene.Camera, x, y float64, vp scene.Viewport) r3.Vec {
	t.Helper()
	ray, ok := c.Ray(x, y, vp)
	require.True(t, ok)
	_, _, f, ok := c.Basis()
	require.True(t, ok)
	return ray.At(c.Target.Sub(ray.Origin).Dot(f) / ray.Dir.Dot(f))
}

// TestZoomToCursorExact catches a zoom that drifts off the cursor. Orthographic
// camera, every value a dyadic fraction: the world point (8, 4) under pixel
// (192, 32) of a 256 x 128 viewport (half height 8, so half width 16) stays
// under it when the half height halves. Expected values are worked by hand:
// the target moves to (4, 2) and the half height becomes 4.
func TestZoomToCursorExact(t *testing.T) {
	s := scene.Scene{Bounds: boxBounds(1), Camera: topDown()}
	vp := scene.Viewport{Width: 256, Height: 128}
	s.Apply(scene.Event{Kind: scene.EventZoomAt, DX: 0, DY: -scene.WheelUnit, X: 192, Y: 32}, vp)

	require.Equal(t, 4.0, s.Camera.HalfHeight)
	require.Equal(t, r3.Vec{X: 4, Y: 2, Z: 0}, s.Camera.Target)
	require.Equal(t, r3.Vec{X: 4, Y: 2, Z: 16}, s.Camera.Eye)

	// Zooming back out about the same pixel restores the camera.
	s.Apply(scene.Event{Kind: scene.EventZoomAt, DX: 0, DY: scene.WheelUnit, X: 192, Y: 32}, vp)
	require.Equal(t, topDown().Target, s.Camera.Target)
	require.Equal(t, 8.0, s.Camera.HalfHeight)
}

// TestZoomToCursorCentre catches a zoom at the viewport centre that moves the
// target: the centre pixel is the target, so only the size changes.
func TestZoomToCursorCentre(t *testing.T) {
	s := scene.Scene{Bounds: boxBounds(1), Camera: topDown()}
	vp := scene.Viewport{Width: 256, Height: 128}
	s.Apply(scene.Event{Kind: scene.EventZoomAt, DX: 0, DY: -scene.WheelUnit, X: 128, Y: 64}, vp)
	require.Equal(t, topDown().Target, s.Camera.Target)
	require.Equal(t, 4.0, s.Camera.HalfHeight)
}

// TestZoomToCursorPerspective catches the perspective zoom drifting off the
// cursor: for several cursors and factors, the point of the target plane under
// the cursor is unchanged within the rounding bound.
func TestZoomToCursorPerspective(t *testing.T) {
	vp := scene.Viewport{Width: 640, Height: 480}
	for _, p := range []scene.Projection{scene.Perspective, scene.Orthographic} {
		for _, cursor := range [][2]float64{{0, 0}, {320, 240}, {600, 100}, {50, 450}} {
			for _, dy := range []float64{-512, -100, 100, 300} {
				s := scene.Fit(boxBounds(1), vp.Aspect(), p)
				before := planeHit(t, s.Camera, cursor[0], cursor[1], vp)
				s.Apply(scene.Event{Kind: scene.EventZoomAt, DX: 0, DY: dy, X: cursor[0], Y: cursor[1]}, vp)
				after := planeHit(t, s.Camera, cursor[0], cursor[1], vp)
				require.InDelta(t, 0, after.Sub(before).Len(), vtest.Bound(100, 64),
					"projection %d cursor %v dy %v", p, cursor, dy)
				requireOrthonormal(t, s.Camera, 64)
			}
		}
	}
}

// TestZoomToCursorLimits catches a zoom past the size limits drifting the
// target: at the limit the camera does not move at all.
func TestZoomToCursorLimits(t *testing.T) {
	vp := scene.Viewport{Width: 640, Height: 480}
	s := scene.Fit(boxBounds(1), vp.Aspect(), scene.Orthographic)
	for range 40 {
		s.Apply(scene.Event{Kind: scene.EventZoomAt, DX: 0, DY: -4096, X: 600, Y: 50}, vp)
	}
	atLimit := s.Camera
	s.Apply(scene.Event{Kind: scene.EventZoomAt, DX: 0, DY: -4096, X: 10, Y: 400}, vp)
	require.Equal(t, atLimit.Target, s.Camera.Target)
	require.Equal(t, atLimit.HalfHeight, s.Camera.HalfHeight)
}

// TestViewPresets catches a wrong axis, sign or handedness in the standard
// views. The bounds span (2, 3, 6), whose diagonal is exactly 7, so the
// orthographic eye distance is exactly 3 * 3.5 and every expected value below
// is exact. Expected eye offsets and screen-right vectors are worked by hand.
func TestViewPresets(t *testing.T) {
	b := scene.Bounds{Min: r3.Vec{X: 0, Y: 0, Z: 0}, Max: r3.Vec{X: 2, Y: 3, Z: 6}}
	centre := r3.Vec{X: 1, Y: 1.5, Z: 3}
	const dist = 10.5
	cases := []struct {
		name   string
		preset scene.ViewPreset
		offset r3.Vec // unit direction from the target to the eye
		right  r3.Vec // screen right
	}{
		{"front", scene.ViewFront, r3.Vec{X: 0, Y: -1, Z: 0}, r3.Vec{X: 1, Y: 0, Z: 0}},
		{"back", scene.ViewBack, r3.Vec{X: 0, Y: 1, Z: 0}, r3.Vec{X: -1, Y: 0, Z: 0}},
		{"left", scene.ViewLeft, r3.Vec{X: -1, Y: 0, Z: 0}, r3.Vec{X: 0, Y: -1, Z: 0}},
		{"right", scene.ViewRight, r3.Vec{X: 1, Y: 0, Z: 0}, r3.Vec{X: 0, Y: 1, Z: 0}},
		{"top", scene.ViewTop, r3.Vec{X: 0, Y: 0, Z: 1}, r3.Vec{X: 1, Y: 0, Z: 0}},
		{"bottom", scene.ViewBottom, r3.Vec{X: 0, Y: 0, Z: -1}, r3.Vec{X: 1, Y: 0, Z: 0}},
	}
	vp := scene.Viewport{Width: 400, Height: 300}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := scene.Fit(b, vp.Aspect(), scene.Orthographic)
			s.Apply(scene.Event{Kind: scene.EventOrbit, DX: 333, DY: -77, X: 0, Y: 0}, vp) // leave the default view first
			s.SetPreset(c.preset, vp.Aspect())
			require.Equal(t, centre, s.Camera.Target)
			require.Equal(t, centre.Add(c.offset.Scale(dist)), s.Camera.Eye)
			right, _, _, ok := s.Camera.Basis()
			require.True(t, ok)
			require.Equal(t, c.right, right)
			requireOrthonormal(t, s.Camera, 8)
			requireFramed(t, s, b, vp)
		})
	}
}

// TestViewPresetIso catches an iso preset that disagrees with the default
// fitted view, and a preset that changes the projection.
func TestViewPresetIso(t *testing.T) {
	vp := scene.Viewport{Width: 400, Height: 300}
	for _, p := range []scene.Projection{scene.Perspective, scene.Orthographic} {
		want := scene.Fit(boxBounds(1), vp.Aspect(), p)
		got := want
		got.Apply(scene.Event{Kind: scene.EventOrbit, DX: 200, DY: 100, X: 0, Y: 0}, vp)
		got.SetPreset(scene.ViewIso, vp.Aspect())
		require.Equal(t, p, got.Camera.Projection)
		require.InDelta(t, 0, got.Camera.Eye.Sub(want.Camera.Eye).Len(), vtest.Bound(100, 16))
	}
}

// requireFramed fails unless every corner of b projects inside the viewport.
func requireFramed(t *testing.T, s scene.Scene, b scene.Bounds, vp scene.Viewport) {
	t.Helper()
	for _, corner := range b.Corners() {
		x, y, depth, ok := s.Camera.ToPixel(corner, vp)
		require.True(t, ok)
		require.True(t, x >= 0 && x <= vp.Width && y >= 0 && y <= vp.Height, "corner %v at (%v, %v)", corner, x, y)
		require.True(t, depth >= -1 && depth <= 1, "corner %v depth %v", corner, depth)
	}
}

// TestFitKeepsDirection catches a fit that turns the view or leaves the model
// clipped after the user zoomed and panned away.
func TestFitKeepsDirection(t *testing.T) {
	vp := scene.Viewport{Width: 800, Height: 400}
	b := boxBounds(1)
	for _, p := range []scene.Projection{scene.Perspective, scene.Orthographic} {
		s := scene.Fit(b, vp.Aspect(), p)
		dirBefore, _ := s.Camera.Eye.Sub(s.Camera.Target).Normalize()
		s.Apply(scene.Event{Kind: scene.EventZoom, DX: 0, DY: 900, X: 0, Y: 0}, vp)
		s.Apply(scene.Event{Kind: scene.EventPan, DX: 300, DY: -200, X: 0, Y: 0}, vp)
		s.Fit(vp.Aspect())
		dirAfter, _ := s.Camera.Eye.Sub(s.Camera.Target).Normalize()
		require.InDelta(t, 0, dirAfter.Sub(dirBefore).Len(), vtest.Bound(1, 16))
		require.Equal(t, b.Center(), s.Camera.Target)
		requireFramed(t, s, b, vp)
	}
}

// TestFitBounds catches a selection fit that centres on the wrong box or
// moves the clip bounds: a corner sub-box becomes the target and is framed,
// the scene bounds stay.
func TestFitBounds(t *testing.T) {
	vp := scene.Viewport{Width: 640, Height: 480}
	s := scene.Fit(boxBounds(1), vp.Aspect(), scene.Perspective)
	sub := scene.Bounds{Min: r3.Vec{X: 0, Y: 0, Z: 0}, Max: r3.Vec{X: 2, Y: 2, Z: 1}}
	s.FitBounds(sub, vp.Aspect())
	require.Equal(t, sub.Center(), s.Camera.Target)
	require.Equal(t, boxBounds(1), s.Bounds)
	requireFramed(t, s, sub, vp)

	before := s.Camera
	s.FitBounds(scene.Bounds{Min: r3.Vec{X: math.NaN(), Y: 0, Z: 0}, Max: r3.Vec{X: 0, Y: 0, Z: 0}}, vp.Aspect())
	require.Equal(t, before, s.Camera)
}

// TestSetProjection catches a projection switch that makes the model jump:
// the plane through the target covers the same screen height before and after,
// and switching back restores the eye.
func TestSetProjection(t *testing.T) {
	vp := scene.Viewport{Width: 640, Height: 480}
	s := scene.Fit(boxBounds(1), vp.Aspect(), scene.Perspective)
	s.Apply(scene.Event{Kind: scene.EventOrbit, DX: 90, DY: 30, X: 0, Y: 0}, vp)
	persp := s.Camera
	// A point 2 mm to the right of the target, on the target plane.
	right, _, _, ok := persp.Basis()
	require.True(t, ok)
	point := persp.Target.Add(right.Scale(2))
	x0, y0, _, _ := persp.ToPixel(point, vp)

	s.SetProjection(scene.Orthographic)
	require.Equal(t, scene.Orthographic, s.Camera.Projection)
	x1, y1, _, _ := s.Camera.ToPixel(point, vp)
	require.InDelta(t, x0, x1, vtest.Bound(1000, 64))
	require.InDelta(t, y0, y1, vtest.Bound(1000, 64))

	s.SetProjection(scene.Perspective)
	require.InDelta(t, 0, s.Camera.Eye.Sub(persp.Eye).Len(), vtest.Bound(100, 64))
}
