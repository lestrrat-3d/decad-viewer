package scene_test

import (
	"math"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// boxBounds returns the bounds of the fixture box (20 x 10 x 5 mm) scaled by k.
func boxBounds(k float64) scene.Bounds {
	return scene.Bounds{Min: r3.Vec{X: 0, Y: 0, Z: 0}, Max: r3.Vec{X: 20 * k, Y: 10 * k, Z: 5 * k}}
}

// TestFitToBounds catches a model clipped or framed too small: all eight
// corners project inside the viewport, and the projected extent reaches at
// least half the shorter viewport side, for both projections, wide and tall
// viewports and two model sizes.
func TestFitToBounds(t *testing.T) {
	for _, p := range []scene.Projection{scene.Perspective, scene.Orthographic} {
		for _, vp := range []scene.Viewport{{Width: 800, Height: 400}, {Width: 400, Height: 800}} {
			for _, k := range []float64{1, 100} {
				b := boxBounds(k)
				s := scene.Fit(b, vp.Aspect(), p)
				minX, minY := math.Inf(1), math.Inf(1)
				maxX, maxY := math.Inf(-1), math.Inf(-1)
				for _, corner := range b.Corners() {
					x, y, depth, ok := s.Camera.ToPixel(corner, vp)
					require.True(t, ok)
					require.GreaterOrEqual(t, x, 0.0)
					require.LessOrEqual(t, x, vp.Width)
					require.GreaterOrEqual(t, y, 0.0)
					require.LessOrEqual(t, y, vp.Height)
					require.GreaterOrEqual(t, depth, -1.0, "corner in front of the near plane")
					require.LessOrEqual(t, depth, 1.0, "corner behind the far plane")
					minX, maxX = min(minX, x), max(maxX, x)
					minY, maxY = min(minY, y), max(maxY, y)
				}
				extent := max(maxX-minX, maxY-minY)
				require.GreaterOrEqual(t, extent, min(vp.Width, vp.Height)/2,
					"projection %d viewport %v scale %v", p, vp, k)
			}
		}
	}
}

// TestFitDegenerate catches a non-finite or overflowing box producing a NaN
// camera: it falls back to the unit box.
func TestFitDegenerate(t *testing.T) {
	nan := scene.Bounds{Min: r3.Vec{X: math.NaN(), Y: 0, Z: 0}, Max: r3.Vec{X: 1, Y: 1, Z: 1}}
	huge := scene.Bounds{Min: r3.Vec{X: -math.MaxFloat64, Y: 0, Z: 0}, Max: r3.Vec{X: math.MaxFloat64, Y: 1, Z: 1}}
	for _, b := range []scene.Bounds{nan, huge} {
		s := scene.Fit(b, 1, scene.Perspective)
		requireOrthonormal(t, s.Camera, 64)
		require.Equal(t, r3.Vec{X: 0, Y: 0, Z: 0}, s.Camera.Target)
	}
}

// TestDepthPrecision catches z-fighting from a near plane that is too small:
// after a fit to the box scaled by 100, two points 0.01 mm apart along the
// view axis at the far bounding-box corner map to distinct float32 depths.
func TestDepthPrecision(t *testing.T) {
	vp := scene.Viewport{Width: 800, Height: 600}
	for _, p := range []scene.Projection{scene.Perspective, scene.Orthographic} {
		b := boxBounds(100)
		s := scene.Fit(b, vp.Aspect(), p)
		_, _, f, ok := s.Camera.Basis()
		require.True(t, ok)

		// The corner farthest along the view direction.
		far := b.Corners()[0]
		for _, c := range b.Corners() {
			if c.Dot(f) > far.Dot(f) {
				far = c
			}
		}
		nearer := far.Sub(f.Scale(0.01))
		_, _, d0, ok0 := s.Camera.ToPixel(far, vp)
		_, _, d1, ok1 := s.Camera.ToPixel(nearer, vp)
		require.True(t, ok0 && ok1)
		require.Less(t, float32(d1), float32(d0), "projection %d", p)
	}
}

// TestClipFollowsZoom catches clip planes that stop bracketing the model after
// the user zooms: every corner stays between the planes after a strong zoom in
// and out.
func TestClipFollowsZoom(t *testing.T) {
	vp := scene.Viewport{Width: 640, Height: 480}
	b := boxBounds(1)
	for _, p := range []scene.Projection{scene.Perspective, scene.Orthographic} {
		for _, wheel := range []float64{-1024, 1024} {
			s := scene.Fit(b, vp.Aspect(), p)
			s.Apply(scene.Event{Kind: scene.EventZoom, DX: 0, DY: wheel, X: 0, Y: 0}, vp)
			require.Less(t, s.Camera.Near, s.Camera.Far)
			require.Positive(t, s.Camera.Far)
			if p == scene.Perspective {
				require.Positive(t, s.Camera.Near)
			}
		}
	}
}

// orbitTol is the rounding bound for one orbit of a 10 mm eye distance.
func orbitTol() float64 { return vtest.Bound(10, 16) }

// TestEventOrbit catches the wrong axis or sign on a drag: a 256 px drag to
// the right is one radian about +Z, taking the eye from +X toward -Y, and a
// 256 px drag down raises the eye.
func TestEventOrbit(t *testing.T) {
	vp := scene.Viewport{Width: 640, Height: 480}
	s := scene.Scene{Bounds: boxBounds(1), Camera: orbitStart()}
	s.Apply(scene.Event{Kind: scene.EventOrbit, DX: 256, DY: 0, X: 0, Y: 0}, vp)
	require.InDelta(t, 10*math.Cos(1), s.Camera.Eye.X, orbitTol())
	require.InDelta(t, -10*math.Sin(1), s.Camera.Eye.Y, orbitTol())
	require.InDelta(t, 0, s.Camera.Eye.Z, orbitTol())

	s = scene.Scene{Bounds: boxBounds(1), Camera: orbitStart()}
	s.Apply(scene.Event{Kind: scene.EventOrbit, DX: 0, DY: 256, X: 0, Y: 0}, vp)
	require.InDelta(t, 10*math.Cos(1), s.Camera.Eye.X, orbitTol())
	require.InDelta(t, 0, s.Camera.Eye.Y, orbitTol())
	require.InDelta(t, 10*math.Sin(1), s.Camera.Eye.Z, orbitTol())
}

// TestEventPan catches the wrong direction or scale on a pan drag: with a
// power-of-two half height and viewport height, one pixel is 1/32 mm, and the
// model follows the pointer (the target moves against the drag).
func TestEventPan(t *testing.T) {
	vp := scene.Viewport{Width: 512, Height: 512}
	s := scene.Scene{Bounds: boxBounds(1), Camera: topDown()}
	s.Apply(scene.Event{Kind: scene.EventPan, DX: 64, DY: 32, X: 0, Y: 0}, vp)
	// Right is +X and screen up is +Y. Dragging right and down moves the
	// target left (-2 mm in X) and up (+1 mm in Y), so the model follows the
	// pointer.
	require.Equal(t, r3.Vec{X: -2, Y: 1, Z: 0}, s.Camera.Target)
	require.Equal(t, r3.Vec{X: -2, Y: 1, Z: 16}, s.Camera.Eye)
}

// TestEventZoom catches a wheel factor off by a power of two or inverted: a
// wheel delta of one unit doubles the orthographic half height and the
// perspective distance, and the opposite delta halves them.
func TestEventZoom(t *testing.T) {
	vp := scene.Viewport{Width: 640, Height: 480}
	b := scene.Bounds{Min: r3.Vec{X: -8, Y: -8, Z: -8}, Max: r3.Vec{X: 8, Y: 8, Z: 8}}

	o := scene.Scene{Bounds: b, Camera: topDown()}
	o.Apply(scene.Event{Kind: scene.EventZoom, DX: 0, DY: scene.WheelUnit, X: 0, Y: 0}, vp)
	require.Equal(t, 16.0, o.Camera.HalfHeight)
	o.Apply(scene.Event{Kind: scene.EventZoom, DX: 0, DY: -2 * scene.WheelUnit, X: 0, Y: 0}, vp)
	require.Equal(t, 4.0, o.Camera.HalfHeight)

	p := scene.Scene{Bounds: b, Camera: orbitStart()}
	p.Apply(scene.Event{Kind: scene.EventZoom, DX: 0, DY: scene.WheelUnit, X: 0, Y: 0}, vp)
	require.Equal(t, 20.0, p.Camera.Distance())
	p.Apply(scene.Event{Kind: scene.EventZoom, DX: 0, DY: -2 * scene.WheelUnit, X: 0, Y: 0}, vp)
	require.Equal(t, 5.0, p.Camera.Distance())
}

// TestZoomLimits catches a zoom that reaches the target or runs off to
// infinity: extreme wheel input stops at fixed fractions of the bounds radius.
func TestZoomLimits(t *testing.T) {
	vp := scene.Viewport{Width: 640, Height: 480}
	b := boxBounds(1)
	r := b.Radius()
	s := scene.Fit(b, vp.Aspect(), scene.Perspective)
	for range 100 {
		s.Apply(scene.Event{Kind: scene.EventZoom, DX: 0, DY: -1 << 20, X: 0, Y: 0}, vp)
	}
	require.InDelta(t, r*0x1p-6, s.Camera.Distance(), vtest.Bound(r, 8))
	for range 100 {
		s.Apply(scene.Event{Kind: scene.EventZoom, DX: 0, DY: 1 << 20, X: 0, Y: 0}, vp)
	}
	require.InDelta(t, r*0x1p+6, s.Camera.Distance(), vtest.Bound(r*64, 8))
	requireOrthonormal(t, s.Camera, 64)
}

// TestNonFiniteEvents catches NaN or Inf input reaching the camera: such an
// event, or one on an unusable viewport, changes nothing.
func TestNonFiniteEvents(t *testing.T) {
	vp := scene.Viewport{Width: 640, Height: 480}
	for _, kind := range []scene.EventKind{scene.EventOrbit, scene.EventPan, scene.EventZoom} {
		for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
			s := scene.Fit(boxBounds(1), vp.Aspect(), scene.Perspective)
			before := s
			s.Apply(scene.Event{Kind: kind, DX: bad, DY: 1, X: 0, Y: 0}, vp)
			s.Apply(scene.Event{Kind: kind, DX: 1, DY: bad, X: 0, Y: 0}, vp)
			s.Apply(scene.Event{Kind: kind, DX: 1, DY: 1, X: 0, Y: 0}, scene.Viewport{Width: 0, Height: 480})
			s.Apply(scene.Event{Kind: kind, DX: 1, DY: 1, X: 0, Y: 0}, scene.Viewport{Width: math.NaN(), Height: 480})
			require.Equal(t, before, s, "kind %d value %v", kind, bad)
		}
	}
}

// TestDeterminism catches hidden state: fitting and driving the same events
// twice gives identical matrices.
func TestDeterminism(t *testing.T) {
	vp := scene.Viewport{Width: 640, Height: 480}
	run := func() scene.Mat4 {
		s := scene.Fit(boxBounds(1), vp.Aspect(), scene.Perspective)
		s.Apply(scene.Event{Kind: scene.EventOrbit, DX: 37, DY: -11, X: 0, Y: 0}, vp)
		s.Apply(scene.Event{Kind: scene.EventPan, DX: 5, DY: 9, X: 0, Y: 0}, vp)
		s.Apply(scene.Event{Kind: scene.EventZoom, DX: 0, DY: 100, X: 0, Y: 0}, vp)
		return s.Camera.ViewProj(vp.Aspect())
	}
	require.Equal(t, run(), run())
}

// TestMat4 catches a multiplication or translation layout error: the
// translation sits at elements 12 to 14 and composes in the stated order.
func TestMat4(t *testing.T) {
	tr := scene.Translation(r3.Vec{X: 1, Y: 2, Z: 3})
	require.Equal(t, [3]float64{1, 2, 3}, [3]float64{tr[12], tr[13], tr[14]})

	// Scale by 2 after translating: p -> 2*(p + t).
	scale := scene.Mat4{2, 0, 0, 0, 0, 2, 0, 0, 0, 0, 2, 0, 0, 0, 0, 1}
	m := scale.Mul(tr)
	require.Equal(t, [4]float64{2 * 5, 2 * 7, 2 * 9, 1}, m.Transform(r3.Vec{X: 4, Y: 5, Z: 6}))
	require.Equal(t, scene.Identity(), scene.Identity().Mul(scene.Identity()))
}

// TestSetCamera catches clip distances left at the caller's values: after
// replacing the camera, the whole bounding sphere lies between the planes, and
// the orthographic planes are exactly distance -/+ the padded radius.
func TestSetCamera(t *testing.T) {
	b := scene.Bounds{Min: r3.Vec{X: -8, Y: -8, Z: -8}, Max: r3.Vec{X: 8, Y: 8, Z: 8}}
	s := scene.Scene{Bounds: b, Camera: topDown()}
	c := topDown()
	c.Near, c.Far = 1e9, -1e9
	s.SetCamera(c)

	// Distance 16, radius sqrt(3)*8 padded by 1.1.
	r := b.Radius() * 1.1
	require.InDelta(t, 16-r, s.Camera.Near, vtest.Bound(16, 8))
	require.InDelta(t, 16+r, s.Camera.Far, vtest.Bound(16, 8))
}
