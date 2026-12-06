package scene

import (
	"math"

	"github.com/lestrrat-3d/r3"
)

// Projection selects how a camera maps depth to size.
type Projection uint8

const (
	// Perspective shrinks distant geometry.
	Perspective Projection = iota
	// Orthographic keeps sizes independent of distance.
	Orthographic
)

// Camera is a view of the world. The viewer orbits about the world +Z axis, as
// decad's coordinates are Z-up.
type Camera struct {
	// Projection selects Perspective or Orthographic.
	Projection Projection
	// Eye is the camera position and Target the point it looks at, in mm.
	Eye, Target r3.Vec
	// Up is the direction that points up on screen. It need not be unit and
	// must not be parallel to Target-Eye.
	Up r3.Vec
	// HalfHeight is half the visible height in mm for Orthographic.
	HalfHeight float64
	// FovY is the vertical field of view in radians for Perspective.
	FovY float64
	// Near and Far are the clip distances along the view direction, in mm.
	Near, Far float64
}

// Viewport is the drawing surface size in pixels.
type Viewport struct {
	Width, Height float64
}

// Aspect returns width over height.
func (v Viewport) Aspect() float64 { return v.Width / v.Height }

// zero is the zero vector, spelled out for exhaustive literals.
var zero = r3.Vec{X: 0, Y: 0, Z: 0}

// Basis returns the unit right, up and forward vectors of the camera. It
// returns false when Eye equals Target, Up is zero or parallel to the view
// direction, or any input is not finite.
func (c Camera) Basis() (right, up, forward r3.Vec, ok bool) {
	forward, ok = c.Target.Sub(c.Eye).Normalize()
	if !ok {
		return zero, zero, zero, false
	}
	right, ok = forward.Cross(c.Up).Normalize()
	if !ok {
		return zero, zero, zero, false
	}
	return right, right.Cross(forward), forward, true
}

// View returns the world-to-camera matrix, or the identity when the basis is
// undefined (see Basis).
func (c Camera) View() Mat4 {
	r, u, f, ok := c.Basis()
	if !ok {
		return Identity()
	}
	return Mat4{
		r.X, u.X, -f.X, 0,
		r.Y, u.Y, -f.Y, 0,
		r.Z, u.Z, -f.Z, 0,
		-r.Dot(c.Eye), -u.Dot(c.Eye), f.Dot(c.Eye), 1,
	}
}

// Proj returns the camera-to-clip matrix for a viewport of the given aspect
// (width over height), in OpenGL clip conventions: depth maps to [-1, 1].
func (c Camera) Proj(aspect float64) Mat4 {
	var m Mat4
	depth := c.Far - c.Near
	if c.Projection == Orthographic {
		m[0] = 1 / (c.HalfHeight * aspect)
		m[5] = 1 / c.HalfHeight
		m[10] = -2 / depth
		m[14] = -(c.Far + c.Near) / depth
		m[15] = 1
		return m
	}
	f := 1 / math.Tan(c.FovY/2)
	m[0] = f / aspect
	m[5] = f
	m[10] = (c.Far + c.Near) / (c.Near - c.Far)
	m[11] = -1
	m[14] = 2 * c.Far * c.Near / (c.Near - c.Far)
	return m
}

// ViewProj returns Proj(aspect) * View().
func (c Camera) ViewProj(aspect float64) Mat4 {
	return c.Proj(aspect).Mul(c.View())
}

// ToPixel returns the pixel position of the world point p in the viewport
// (origin top-left, y down) and its normalised depth in [-1, 1]. It returns
// false for a point on or behind the camera plane.
func (c Camera) ToPixel(p r3.Vec, vp Viewport) (x, y, depth float64, ok bool) {
	h := c.ViewProj(vp.Aspect()).Transform(p)
	if !(h[3] > 0) {
		return 0, 0, 0, false
	}
	return (h[0]/h[3] + 1) * vp.Width / 2, (1 - h[1]/h[3]) * vp.Height / 2, h[2] / h[3], true
}

// Distance returns the distance from the eye to the target.
func (c Camera) Distance() float64 { return c.Target.Sub(c.Eye).Len() }

// maxElevation keeps the eye off the poles. A power of two keeps the clamp
// exact in binary64.
const maxElevation = math.Pi/2 - 0x1p-8

// Orbit turns the eye about the target: dAz about the world +Z axis and dEl
// toward it, both in radians. Elevation is clamped below the poles. The eye
// distance is kept and Up becomes world +Z. Non-finite input leaves the camera
// unchanged.
func (c *Camera) Orbit(dAz, dEl float64) {
	if !finite(dAz, dEl) {
		return
	}
	offset := c.Eye.Sub(c.Target)
	d := offset.Len()
	if !(d > 0) || !finite(d) {
		return
	}
	az := math.Atan2(offset.Y, offset.X)
	if offset.X == 0 && offset.Y == 0 {
		// At the pole, Up carries the heading of the preset.
		pole := math.Copysign(1, offset.Z)
		az = math.Atan2(-pole*c.Up.Y, -pole*c.Up.X)
	}
	el := math.Asin(max(-1, min(1, offset.Z/d)))
	az += dAz
	el = max(-maxElevation, min(maxElevation, el+dEl))
	ce := math.Cos(el)
	c.Eye = c.Target.Add(r3.Vec{X: d * ce * math.Cos(az), Y: d * ce * math.Sin(az), Z: d * math.Sin(el)})
	c.Up = r3.Vec{X: 0, Y: 0, Z: 1}
}

// Pan moves the target and eye together by right and up distances in mm along
// the camera's right and up vectors. Non-finite input, or a camera without a
// basis, leaves the camera unchanged.
func (c *Camera) Pan(right, up float64) {
	r, u, _, ok := c.Basis()
	if !ok || !finite(right, up) {
		return
	}
	shift := r.Scale(right).Add(u.Scale(up))
	c.Eye = c.Eye.Add(shift)
	c.Target = c.Target.Add(shift)
}

// Zoom scales the view: the eye distance for Perspective and HalfHeight for
// Orthographic. A factor above 1 zooms out. A factor that is not finite and
// positive leaves the camera unchanged.
func (c *Camera) Zoom(factor float64) {
	if !(factor > 0) || math.IsInf(factor, 0) {
		return
	}
	if c.Projection == Orthographic {
		c.HalfHeight *= factor
		return
	}
	c.Eye = c.Target.Add(c.Eye.Sub(c.Target).Scale(factor))
}

// finite reports whether every value is neither NaN nor infinite.
func finite(vs ...float64) bool {
	for _, v := range vs {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}
