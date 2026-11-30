package scene

import (
	"math"

	"github.com/lestrrat-3d/r3"
)

// ViewPreset names a standard view direction.
type ViewPreset uint8

const (
	// ViewFront looks along +Y from the -Y side, with +X to the right.
	ViewFront ViewPreset = iota
	// ViewBack looks along -Y from the +Y side.
	ViewBack
	// ViewLeft looks along +X from the -X side.
	ViewLeft
	// ViewRight looks along -X from the +X side.
	ViewRight
	// ViewTop looks down -Z, with +X to the right and +Y up.
	ViewTop
	// ViewBottom looks up +Z, with +X to the right and -Y up.
	ViewBottom
	// ViewIso is the direction Fit uses.
	ViewIso
	numViewPresets
)

// NumViewPresets is the number of presets.
const NumViewPresets = int(numViewPresets)

// presetAxes returns the direction from the target toward the eye and the up
// vector of a preset. Every component is 0 or 1 in magnitude, except for the
// iso direction.
func presetAxes(p ViewPreset) (dir, up r3.Vec) {
	z := r3.Vec{X: 0, Y: 0, Z: 1}
	switch p {
	case ViewFront:
		return r3.Vec{X: 0, Y: -1, Z: 0}, z
	case ViewBack:
		return r3.Vec{X: 0, Y: 1, Z: 0}, z
	case ViewLeft:
		return r3.Vec{X: -1, Y: 0, Z: 0}, z
	case ViewRight:
		return r3.Vec{X: 1, Y: 0, Z: 0}, z
	case ViewTop:
		return z, r3.Vec{X: 0, Y: 1, Z: 0}
	case ViewBottom:
		return r3.Vec{X: 0, Y: 0, Z: -1}, r3.Vec{X: 0, Y: -1, Z: 0}
	case numViewPresets:
	}
	dir, _ = defaultViewDir.Normalize()
	return dir, z
}

// SetPreset frames the whole scene from a preset direction in a viewport of
// the given aspect. The projection stays. An unknown preset is ViewIso.
func (s *Scene) SetPreset(p ViewPreset, aspect float64) {
	b, aspect := sanitize(s.Bounds, aspect)
	dir, up := presetAxes(p)
	s.Camera.Up = up
	s.frame(b, aspect, dir)
}

// Fit reframes the whole scene along the current view direction and keeps Up.
func (s *Scene) Fit(aspect float64) { s.FitBounds(s.Bounds, aspect) }

// FitBounds frames the bounding sphere of b along the current view direction.
// A box that is not finite changes nothing. s.Bounds, which sets the clip
// distances, stays.
func (s *Scene) FitBounds(b Bounds, aspect float64) {
	if !finite(b.Min.X, b.Min.Y, b.Min.Z, b.Max.X, b.Max.Y, b.Max.Z) || !finite(b.Radius()) {
		return
	}
	_, aspect = sanitize(s.Bounds, aspect)
	dir, ok := s.Camera.Eye.Sub(s.Camera.Target).Normalize()
	if !ok {
		dir, _ = defaultViewDir.Normalize()
	}
	s.frame(b, aspect, dir)
}

// SetProjection switches the projection and keeps the apparent size of the
// plane through the target, so the model does not jump. It does nothing when
// the camera already uses p or has no usable eye distance.
func (s *Scene) SetProjection(p Projection) {
	c := &s.Camera
	if c.Projection == p {
		return
	}
	if !(c.FovY > 0) {
		c.FovY = defaultFovY
	}
	tan := math.Tan(c.FovY / 2)
	d := c.Distance()
	if !(d > 0) || !finite(d) {
		return
	}
	dir, _ := c.Eye.Sub(c.Target).Normalize()
	if p == Orthographic {
		c.HalfHeight = d * tan
	} else {
		d = max(c.HalfHeight, 0x1p-20) / tan
		c.Eye = c.Target.Add(dir.Scale(d))
	}
	c.Projection = p
	s.clip()
}

// halfExtent returns the half height in mm of the plane through the target
// that the view covers.
func (c Camera) halfExtent() float64 {
	if c.Projection == Orthographic {
		return c.HalfHeight
	}
	return c.Distance() * math.Tan(c.FovY/2)
}

// maxCursorNDC bounds the cursor, in normalised device coordinates, that
// ZoomAt honours: four viewports away from the centre.
const maxCursorNDC = 4

// ZoomAt scales the view by factor (above 1 zooms out) so that the point of
// the plane through the target under the pixel (x, y) stays under it. The
// size limits of the plain zoom apply. Non-finite input, a camera without a
// basis or a viewport under 1 px on a side changes nothing.
func (s *Scene) ZoomAt(factor, x, y float64, vp Viewport) {
	if !(factor > 0) || math.IsInf(factor, 0) || !finite(x, y) ||
		!(vp.Width >= 1) || !(vp.Height >= 1) || !finite(vp.Width, vp.Height) {
		return
	}
	right, up, forward, ok := s.Camera.Basis()
	if !ok {
		return
	}
	before, dist := s.Camera.halfExtent(), s.Camera.Distance()
	s.zoom(factor)
	delta := before - s.Camera.halfExtent()
	if s.Camera.Projection == Perspective {
		dist = s.Camera.Distance()
	}

	// The cursor in normalised device coordinates, y up. The world point under
	// it is target + right*(nx*aspect*half) + up*(ny*half), so moving the
	// target by those terms of the change in half extent keeps it fixed.
	// A cursor far outside the viewport is clamped, so a crafted position
	// cannot throw the target out of floating-point range.
	nx := max(-maxCursorNDC, min(maxCursorNDC, x/vp.Width*2-1))
	ny := max(-maxCursorNDC, min(maxCursorNDC, 1-y/vp.Height*2))
	shift := right.Scale(nx * vp.Aspect() * delta).Add(up.Scale(ny * delta))
	s.Camera.Target = s.Camera.Target.Add(shift)
	s.Camera.Eye = s.Camera.Target.Sub(forward.Scale(dist))
	s.clip()
}
