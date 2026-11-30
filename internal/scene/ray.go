package scene

import (
	"math"

	"github.com/lestrrat-3d/r3"
)

// Ray is a half line through the scene. Dir is a unit vector.
type Ray struct {
	Origin, Dir r3.Vec
}

// noRay is the zero ray returned with a false flag.
var noRay = Ray{Origin: zero, Dir: zero}

// At returns the point t mm along the ray.
func (r Ray) At(t float64) r3.Vec { return r.Origin.Add(r.Dir.Scale(t)) }

// Ray returns the ray through the pixel position (x, y) of the viewport
// (origin top-left, y down). It starts on the eye plane: at the eye for a
// perspective camera, at the pixel's point on the plane through the eye for an
// orthographic one. It returns false when the camera has no basis, an input is
// not finite or the viewport is under 1 px on a side.
//
// The ray is built from the camera basis and field of view, not from the
// inverse of the projection matrix, so it is an independent check of
// Camera.ToPixel.
func (c Camera) Ray(x, y float64, vp Viewport) (Ray, bool) {
	if !finite(x, y, vp.Width, vp.Height) || !(vp.Width >= 1) || !(vp.Height >= 1) {
		return noRay, false
	}
	right, up, forward, ok := c.Basis()
	if !ok {
		return noRay, false
	}
	nx := x/vp.Width*2 - 1
	ny := 1 - y/vp.Height*2
	aspect := vp.Aspect()
	if c.Projection == Orthographic {
		origin := c.Eye.Add(right.Scale(nx * aspect * c.HalfHeight)).Add(up.Scale(ny * c.HalfHeight))
		return Ray{Origin: origin, Dir: forward}, finite(origin.X, origin.Y, origin.Z)
	}
	t := math.Tan(c.FovY / 2)
	dir, ok := forward.Add(right.Scale(nx * aspect * t)).Add(up.Scale(ny * t)).Normalize()
	if !ok {
		return noRay, false
	}
	return Ray{Origin: c.Eye, Dir: dir}, true
}
