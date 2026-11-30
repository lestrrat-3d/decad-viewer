package scene_test

import (
	"math"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// topDown returns a camera 16 mm above the origin looking down -Z with +Y up
// and a power-of-two half height, so every intermediate value is exact in
// binary64.
func topDown() scene.Camera {
	return scene.Camera{
		Projection: scene.Orthographic,
		Eye:        r3.Vec{X: 0, Y: 0, Z: 16}, Target: r3.Vec{X: 0, Y: 0, Z: 0}, Up: r3.Vec{X: 0, Y: 1, Z: 0},
		HalfHeight: 8, FovY: 0, Near: 1, Far: 33,
	}
}

// TestExactOrthoProjection catches matrix layout, sign and handedness errors:
// integer points under a power-of-two orthographic camera land on exact pixel
// positions computed from the analytic formula, +X goes right, +Y goes up and
// depth grows away from the eye.
func TestExactOrthoProjection(t *testing.T) {
	vp := scene.Viewport{Width: 800, Height: 400}
	halfW := 8.0 * vp.Aspect()
	cases := []r3.Vec{
		{X: 0, Y: 0, Z: 0}, {X: 4, Y: 2, Z: 0}, {X: -8, Y: 6, Z: 0}, {X: 16, Y: -8, Z: 0}, {X: 4, Y: 2, Z: 8},
	}
	for _, p := range cases {
		x, y, depth, ok := topDown().ToPixel(p, vp)
		require.True(t, ok)
		require.Equal(t, (p.X/halfW+1)*vp.Width/2, x, "x of %v", p)
		require.Equal(t, (1-p.Y/8)*vp.Height/2, y, "y of %v", p)

		// Depth: camera-space distance d = 16 - p.Z, mapped linearly from
		// [near, far] = [1, 33] to [-1, 1].
		d := 16 - p.Z
		require.Equal(t, (d-1)/(33-1)*2-1, depth, "depth of %v", p)
	}
}

// TestPerspectiveAxisPoint catches an off-centre projection: a point on the
// view axis lands exactly on the viewport centre at any depth.
func TestPerspectiveAxisPoint(t *testing.T) {
	c := scene.Camera{
		Projection: scene.Perspective,
		Eye:        r3.Vec{X: 0, Y: 0, Z: 16}, Target: r3.Vec{X: 0, Y: 0, Z: 0}, Up: r3.Vec{X: 0, Y: 1, Z: 0},
		HalfHeight: 0, FovY: math.Pi / 3, Near: 1, Far: 100,
	}
	vp := scene.Viewport{Width: 640, Height: 480}
	for _, z := range []float64{-8, 0, 8, 12} {
		x, y, _, ok := c.ToPixel(r3.Vec{X: 0, Y: 0, Z: z}, vp)
		require.True(t, ok)
		require.Equal(t, 320.0, x)
		require.Equal(t, 240.0, y)
	}
}

// TestBehindCamera catches a point behind the eye being drawn: it has no pixel.
func TestBehindCamera(t *testing.T) {
	c := scene.Camera{
		Projection: scene.Perspective,
		Eye:        r3.Vec{X: 0, Y: 0, Z: 16}, Target: r3.Vec{X: 0, Y: 0, Z: 0}, Up: r3.Vec{X: 0, Y: 1, Z: 0},
		HalfHeight: 0, FovY: math.Pi / 3, Near: 1, Far: 100,
	}
	x, y, depth, ok := c.ToPixel(r3.Vec{X: 0, Y: 0, Z: 20}, scene.Viewport{Width: 64, Height: 64})
	require.False(t, ok)
	require.Zero(t, x+y+depth)
}

// requireOrthonormal fails unless the camera basis is finite and orthonormal
// within a bound for n rounding operations.
func requireOrthonormal(t testing.TB, c scene.Camera, ops int) {
	t.Helper()
	r, u, f, ok := c.Basis()
	require.True(t, ok, "basis undefined")
	for name, v := range map[string]r3.Vec{"right": r, "up": u, "forward": f} {
		require.InDelta(t, 1, v.Len(), vtest.Bound(1, ops), "%s is not unit", name)
	}
	require.InDelta(t, 0, r.Dot(u), vtest.Bound(1, ops))
	require.InDelta(t, 0, r.Dot(f), vtest.Bound(1, ops))
	require.InDelta(t, 0, u.Dot(f), vtest.Bound(1, ops))
}

// orbitStart is a perspective camera 10 mm from the origin on the +X axis.
func orbitStart() scene.Camera {
	return scene.Camera{
		Projection: scene.Perspective,
		Eye:        r3.Vec{X: 10, Y: 0, Z: 0}, Target: r3.Vec{X: 0, Y: 0, Z: 0}, Up: r3.Vec{X: 0, Y: 0, Z: 1},
		HalfHeight: 0, FovY: math.Pi / 4, Near: 1, Far: 100,
	}
}

// TestOrbitInvariants catches accumulated drift: after 1000 orbit steps the
// eye is still 10 mm from the target and the basis is orthonormal, within
// rounding bounds that grow with the step count.
func TestOrbitInvariants(t *testing.T) {
	c := orbitStart()
	for i := range 1000 {
		c.Orbit(0.01, 0.0005*math.Sin(float64(i)))
	}
	const steps = 1000
	require.InDelta(t, 10, c.Distance(), vtest.Bound(10, 16*steps))
	requireOrthonormal(t, c, 16*steps)
}

// TestElevationPole catches a gimbal flip or NaN at the poles: orbiting far
// past +90 and -90 degrees clamps the elevation, keeps a finite orthonormal
// basis, and the eye height stays at the clamp.
func TestElevationPole(t *testing.T) {
	for _, dEl := range []float64{10, -10} {
		c := orbitStart()
		c.Orbit(0.3, dEl)
		requireOrthonormal(t, c, 64)

		// The clamp is pi/2 - 2^-8, so the eye sits sin(that) = cos(2^-8) of
		// the distance off the equator.
		want := math.Copysign(10*math.Cos(0x1p-8), dEl)
		require.InDelta(t, want, c.Eye.Z-c.Target.Z, vtest.Bound(10, 16))
	}
}

// TestOrbitKeepsTarget catches an orbit that moves the target: the target is
// the fixed point of the turn.
func TestOrbitKeepsTarget(t *testing.T) {
	c := orbitStart()
	c.Target = r3.Vec{X: 3, Y: -2, Z: 5}
	c.Eye = c.Target.Add(r3.Vec{X: 10, Y: 0, Z: 0})
	c.Orbit(1, 0.25)
	require.Equal(t, r3.Vec{X: 3, Y: -2, Z: 5}, c.Target)
	require.InDelta(t, 10, c.Distance(), vtest.Bound(10, 16))
}
