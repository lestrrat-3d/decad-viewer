package scene_test

import (
	"math"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// TestRayOrthoExact catches a half-pixel offset or wrong ray origin: the ray
// through the centre of pixel (i, j) of a 256 x 128 viewport under the
// power-of-two top-down camera starts at the analytic point on the eye plane
// and points straight down.
func TestRayOrthoExact(t *testing.T) {
	vp := scene.Viewport{Width: 256, Height: 128}
	for _, px := range [][2]float64{{0, 0}, {191, 31}, {128, 64}, {255, 127}} {
		x, y := px[0]+0.5, px[1]+0.5
		ray, ok := topDown().Ray(x, y, vp)
		require.True(t, ok)
		// Half width 16 mm and half height 8 mm over 128 and 64 px: 1/8 mm per pixel.
		want := r3.Vec{X: (x - 128) / 8, Y: (64 - y) / 8, Z: 16}
		require.Equal(t, want, ray.Origin)
		require.Equal(t, r3.Vec{X: 0, Y: 0, Z: -1}, ray.Dir)
	}
}

// TestRayPerspectiveAxis catches an off-centre perspective ray: the centre
// pixel looks straight along the view direction from the eye.
func TestRayPerspectiveAxis(t *testing.T) {
	c := topDown()
	c.Projection = scene.Perspective
	c.FovY = math.Pi / 2
	ray, ok := c.Ray(320, 240, scene.Viewport{Width: 640, Height: 480})
	require.True(t, ok)
	require.Equal(t, c.Eye, ray.Origin)
	require.Equal(t, r3.Vec{X: 0, Y: 0, Z: -1}, ray.Dir)

	// 90 degrees vertically: the top-centre pixel looks 45 degrees up the screen.
	ray, ok = c.Ray(320, 0, scene.Viewport{Width: 640, Height: 480})
	require.True(t, ok)
	require.InDelta(t, math.Sqrt2/2, ray.Dir.Y, vtest.Bound(1, 8))
	require.InDelta(t, -math.Sqrt2/2, ray.Dir.Z, vtest.Bound(1, 8))
}

// TestRayProjectRoundTrip catches an unproject that does not invert the
// projection: a point on each ray, projected with the matrix path, lands on
// the pixel the ray was cast through, for both projections and any view.
func TestRayProjectRoundTrip(t *testing.T) {
	vp := scene.Viewport{Width: 800, Height: 600}
	for _, p := range []scene.Projection{scene.Perspective, scene.Orthographic} {
		s := scene.Fit(boxBounds(1), vp.Aspect(), p)
		s.Apply(scene.Event{Kind: scene.EventOrbit, DX: 123, DY: -45, X: 0, Y: 0}, vp)
		for _, px := range [][2]float64{{0, 0}, {400, 300}, {799, 599}, {13.25, 500.5}} {
			ray, ok := s.Camera.Ray(px[0], px[1], vp)
			require.True(t, ok)
			require.InDelta(t, 1, ray.Dir.Len(), vtest.Bound(1, 8))
			for _, dist := range []float64{s.Camera.Near, s.Camera.Distance(), s.Camera.Far} {
				_, _, f, _ := s.Camera.Basis()
				// A point dist along the view axis from the eye plane.
				pt := ray.At(dist / ray.Dir.Dot(f))
				x, y, _, ok := s.Camera.ToPixel(pt, vp)
				require.True(t, ok)
				require.InDelta(t, px[0], x, vtest.Bound(1000, 64))
				require.InDelta(t, px[1], y, vtest.Bound(1000, 64))
			}
		}
	}
}

// TestRayRejects catches NaN rays: non-finite pixels, an empty viewport and a
// camera without a basis give no ray.
func TestRayRejects(t *testing.T) {
	vp := scene.Viewport{Width: 100, Height: 100}
	_, ok := topDown().Ray(math.NaN(), 0, vp)
	require.False(t, ok)
	_, ok = topDown().Ray(0, math.Inf(1), vp)
	require.False(t, ok)
	_, ok = topDown().Ray(0, 0, scene.Viewport{Width: 0, Height: 100})
	require.False(t, ok)
	c := topDown()
	c.Eye = c.Target
	_, ok = c.Ray(0, 0, vp)
	require.False(t, ok)
}
