package session

import "github.com/lestrrat-3d/decad-viewer/internal/scene"

// Navigation is camera motion from a six-axis device for one frame.
type Navigation struct {
	// Azimuth turns the model toward the right and Elevation tilts the eye up,
	// both in radians, as a drag to the right and a drag down do.
	Azimuth, Elevation float64
	// PanX and PanY move the content right and up, in view heights.
	PanX, PanY float64
	// Zoom is in octaves about the screen centre; positive zooms in.
	Zoom float64
}

// Navigate moves the camera by one step of device motion. It goes through the
// same scene events as a drag and a wheel step, so their limits (elevation
// below the poles, zoom between fixed fractions of the bounds, capped deltas,
// no change for non-finite values) apply. It returns true when the camera may
// have changed.
func (s *Session) Navigate(n Navigation) bool {
	var none Navigation
	if n == none {
		return false
	}
	if n.Azimuth != 0 || n.Elevation != 0 {
		s.sc.Apply(scene.Event{
			Kind: scene.EventOrbit, DX: n.Azimuth / scene.OrbitRadiansPerPixel, DY: n.Elevation / scene.OrbitRadiansPerPixel,
			X: 0, Y: 0,
		}, s.vp)
	}
	if n.PanX != 0 || n.PanY != 0 {
		s.sc.Apply(scene.Event{
			Kind: scene.EventPan, DX: n.PanX * s.vp.Height, DY: -n.PanY * s.vp.Height, X: 0, Y: 0,
		}, s.vp)
	}
	if n.Zoom != 0 {
		s.sc.Apply(scene.Event{
			Kind: scene.EventZoomAt, DX: 0, DY: -n.Zoom * scene.WheelUnit, X: s.vp.Width / 2, Y: s.vp.Height / 2,
		}, s.vp)
	}
	return true
}
