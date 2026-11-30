package scene

import (
	"math"

	"github.com/lestrrat-3d/r3"
)

// Bounds is an axis-aligned box in mm.
type Bounds struct {
	Min, Max r3.Vec
}

// Union returns the smallest box holding both b and o.
func (b Bounds) Union(o Bounds) Bounds {
	return Bounds{
		Min: r3.Vec{X: min(b.Min.X, o.Min.X), Y: min(b.Min.Y, o.Min.Y), Z: min(b.Min.Z, o.Min.Z)},
		Max: r3.Vec{X: max(b.Max.X, o.Max.X), Y: max(b.Max.Y, o.Max.Y), Z: max(b.Max.Z, o.Max.Z)},
	}
}

// Center returns the box centre.
func (b Bounds) Center() r3.Vec { return b.Min.Add(b.Max).Scale(0.5) }

// Radius returns the radius of the sphere about Center that holds the box.
func (b Bounds) Radius() float64 { return b.Max.Sub(b.Min).Len() / 2 }

// Corners returns the eight corners of the box.
func (b Bounds) Corners() [8]r3.Vec {
	var out [8]r3.Vec
	for i := range out {
		p := b.Min
		if i&1 != 0 {
			p.X = b.Max.X
		}
		if i&2 != 0 {
			p.Y = b.Max.Y
		}
		if i&4 != 0 {
			p.Z = b.Max.Z
		}
		out[i] = p
	}
	return out
}

// Scene holds what the user looks at and the camera that looks at it.
type Scene struct {
	// Bounds is the union of the body bounds in world coordinates.
	Bounds Bounds
	// Camera is the current view. Its clip distances follow Bounds.
	Camera Camera
}

const (
	// defaultFovY is the vertical field of view a fitted perspective camera
	// uses: 45 degrees.
	defaultFovY = math.Pi / 4
	// fitMargin leaves a margin around the bounding sphere.
	fitMargin = 1.1
	// zoomMinFraction and zoomMaxFraction limit the eye distance and the
	// orthographic half height to these multiples of the bounds radius.
	zoomMinFraction = 0x1p-6
	zoomMaxFraction = 0x1p+6
)

// defaultViewDir points from the target toward the eye of a fitted camera: from
// the front-right-above, in decad's Z-up world.
var defaultViewDir = r3.Vec{X: 1, Y: -1.25, Z: 0.75}

// Fit returns a scene whose camera frames the whole bounding sphere of b in a
// viewport of the given aspect (width over height), seen from the default
// direction. A non-finite b, or one whose diagonal overflows, gives the unit
// box.
func Fit(b Bounds, aspect float64, p Projection) Scene {
	b, aspect = sanitize(b, aspect)
	s := Scene{Bounds: b, Camera: Camera{
		Projection: p, Eye: zero, Target: b.Center(), Up: r3.Vec{X: 0, Y: 0, Z: 1},
		HalfHeight: 0, FovY: defaultFovY, Near: 0, Far: 0,
	}}
	dir, _ := defaultViewDir.Normalize()
	s.frame(b, aspect, dir)
	return s
}

// sanitize replaces a non-finite or overflowing box, or an unusable aspect,
// with the unit box and aspect 1.
func sanitize(b Bounds, aspect float64) (Bounds, float64) {
	if !finite(b.Min.X, b.Min.Y, b.Min.Z, b.Max.X, b.Max.Y, b.Max.Z) || !finite(b.Radius()) ||
		!(aspect > 0) || math.IsInf(aspect, 0) {
		return Bounds{Min: r3.Vec{X: -0.5, Y: -0.5, Z: -0.5}, Max: r3.Vec{X: 0.5, Y: 0.5, Z: 0.5}}, 1
	}
	return b, aspect
}

// frame points the camera at the centre of b from direction dir (from the
// target toward the eye, unit) and sizes the view so the bounding sphere of b
// fits, then refreshes the clip distances. Projection, Up and FovY are kept.
func (s *Scene) frame(b Bounds, aspect float64, dir r3.Vec) {
	radius := max(b.Radius(), 0x1p-10)
	c := &s.Camera
	if !(c.FovY > 0) {
		c.FovY = defaultFovY
	}
	c.Target = b.Center()
	var dist float64
	if c.Projection == Orthographic {
		c.HalfHeight = radius * fitMargin * max(1, 1/aspect)
		dist = radius * 3
	} else {
		half := min(c.FovY/2, math.Atan(math.Tan(c.FovY/2)*aspect))
		dist = radius * fitMargin / math.Sin(half)
	}
	c.Eye = c.Target.Add(dir.Scale(dist))
	s.clip()
}

// SetCamera replaces the camera with c and recomputes its clip distances from
// the bounds. c's own Near and Far are ignored.
func (s *Scene) SetCamera(c Camera) {
	s.Camera = c
	s.clip()
}

// clip sets the camera's clip distances from the bounding sphere and the
// current eye distance, so the sphere stays between them whatever the user
// did. A perspective near plane stays a fixed fraction of the far plane, which
// bounds the depth precision loss.
func (s *Scene) clip() {
	d := s.Camera.Distance()
	r := s.Bounds.Radius() * fitMargin
	s.Camera.Far = d + r
	if s.Camera.Projection == Orthographic {
		s.Camera.Near = d - r
		return
	}
	s.Camera.Near = max(d-r, s.Camera.Far*nearFraction)
}

// nearFraction is the smallest perspective near plane as a fraction of the far
// plane.
const nearFraction = 0x1p-10

// OrbitRadiansPerPixel is the orbit sensitivity. It is a power of two, so a
// drag of a multiple of 256 px is an exact number of radians.
const OrbitRadiansPerPixel = 0x1p-8

// WheelUnit is the wheel delta that halves or doubles the zoom. It is a power
// of two, so a delta of a multiple of it is an exact power-of-two factor.
const WheelUnit = 256.0

// maxDelta caps one event's pixel or wheel delta, so a crafted value cannot
// overflow the camera in one step.
const maxDelta = 0x1p+20

// EventKind names a kind of pointer input.
type EventKind uint8

const (
	// EventOrbit is a drag that turns the view. DX and DY are pixels.
	EventOrbit EventKind = iota
	// EventPan is a drag that slides the view. DX and DY are pixels.
	EventPan
	// EventZoom is a wheel step. DY is the wheel delta; positive zooms out.
	EventZoom
	// EventZoomAt is a wheel step that keeps the world point under the cursor
	// (X, Y in pixels) under it. DY is the wheel delta; positive zooms out.
	EventZoomAt
)

// Event is one pointer or wheel input, in CSS or framebuffer pixels as long as
// the viewport uses the same.
type Event struct {
	Kind   EventKind
	DX, DY float64
	// X and Y are the cursor position in pixels, used by EventZoomAt.
	X, Y float64
}

// Apply changes the camera as the event says and refreshes the clip distances.
// Dragging right turns the model toward the right (the eye moves left), and
// dragging down tilts the eye up. A pan drags the model with the pointer. A
// non-finite event, or a viewport under 1 px on a side, changes nothing.
func (s *Scene) Apply(ev Event, vp Viewport) {
	if !finite(ev.DX, ev.DY, ev.X, ev.Y) || !(vp.Width >= 1) || !(vp.Height >= 1) || !finite(vp.Width, vp.Height) {
		return
	}
	ev.DX = max(-maxDelta, min(maxDelta, ev.DX))
	ev.DY = max(-maxDelta, min(maxDelta, ev.DY))
	switch ev.Kind {
	case EventOrbit:
		s.Camera.Orbit(-ev.DX*OrbitRadiansPerPixel, ev.DY*OrbitRadiansPerPixel)
	case EventPan:
		perPixel := s.worldPerPixel(vp)
		s.Camera.Pan(-ev.DX*perPixel, ev.DY*perPixel)
	case EventZoom:
		s.zoom(math.Exp2(max(-64, min(64, ev.DY/WheelUnit))))
	case EventZoomAt:
		s.ZoomAt(math.Exp2(max(-64, min(64, ev.DY/WheelUnit))), ev.X, ev.Y, vp)
	}
	s.clip()
}

// worldPerPixel returns the mm one pixel covers at the target's depth.
func (s *Scene) worldPerPixel(vp Viewport) float64 {
	if s.Camera.Projection == Orthographic {
		return 2 * s.Camera.HalfHeight / vp.Height
	}
	return 2 * s.Camera.Distance() * math.Tan(s.Camera.FovY/2) / vp.Height
}

// zoom applies a zoom factor, keeping the eye distance and the orthographic
// half height within fixed fractions of the bounds radius.
func (s *Scene) zoom(factor float64) {
	r := max(s.Bounds.Radius(), 0x1p-10)
	lo, hi := r*zoomMinFraction, r*zoomMaxFraction
	if s.Camera.Projection == Orthographic {
		s.Camera.HalfHeight = max(lo, min(hi, s.Camera.HalfHeight*factor))
		return
	}
	d := s.Camera.Distance()
	if !(d > 0) {
		return
	}
	s.Camera.Zoom(max(lo, min(hi, d*factor)) / d)
}
