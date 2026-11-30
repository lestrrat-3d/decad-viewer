package session

import (
	"math"
	"slices"

	"github.com/lestrrat-3d/decad-viewer/internal/scene"
)

// PointerKind names a pointer event.
type PointerKind uint8

const (
	// PointerDown is a button press or a finger touching down.
	PointerDown PointerKind = iota
	// PointerMove is a move of any pointer; a pointer that is not down is a
	// hover.
	PointerMove
	// PointerUp is a release or a finger lifting.
	PointerUp
	// PointerCancel is a pointer the browser took away.
	PointerCancel
)

// Mods are the modifier keys held during an event.
type Mods struct {
	Shift, Ctrl, Alt, Meta bool
}

// PointerEvent is one pointer event in framebuffer pixels.
type PointerEvent struct {
	Kind PointerKind
	// ID identifies the pointer across its down, move and up events.
	ID int
	// Touch is true for a finger, false for a mouse or a pen.
	Touch bool
	X, Y  float64
	// Button is the button that changed: 0 primary, 1 middle, 2 secondary.
	Button int
	Mods   Mods
}

// WheelMode is the unit of a wheel delta.
type WheelMode uint8

const (
	// WheelPixels counts pixels.
	WheelPixels WheelMode = iota
	// WheelLines counts text lines.
	WheelLines
	// WheelPages counts pages.
	WheelPages
)

// WheelEvent is one wheel or trackpad scroll event at a cursor position in
// framebuffer pixels. Ctrl is set by browsers on a trackpad pinch.
type WheelEvent struct {
	X, Y float64
	// DX and DY are the deltas as the browser reports them, in CSS pixels for
	// WheelPixels.
	DX, DY float64
	Mode   WheelMode
	// PixelScale is the framebuffer pixels per delta pixel; a scroll pan moves
	// the view by DX and DY times it. Zero means 1.
	PixelScale float64
	Mods       Mods
}

// KeyEvent is one key press. Key is the DOM key value.
type KeyEvent struct {
	Key  string
	Mods Mods
}

const (
	lineHeightPx = 16
	pageHeightPx = 800
	// pinchGain scales a ctrl-wheel delta, which browsers report in small
	// steps for a trackpad pinch, to the wheel unit.
	pinchGain = 4
	// trackpadMaxDelta is the largest whole-number pixel delta a scroll event
	// may have and still count as a trackpad scroll. Mouse wheels report 100
	// or more per notch.
	trackpadMaxDelta = 50
	// keyOrbitRadians is the orbit step of an arrow key: 15 degrees.
	keyOrbitRadians = math.Pi / 12
	// keyPanPx is the pan step of shift plus an arrow key.
	keyPanPx = 32
	// keyZoomWheel is the wheel delta one zoom key press stands for.
	keyZoomWheel = scene.WheelUnit / 4
)

// pointer is a pointer that is down.
type pointer struct {
	id    int
	touch bool
	x, y  float64
	pan   bool
}

// inputState is the pointers that are down, in the order they went down.
type inputState struct {
	down []pointer
}

func newInputState() inputState { return inputState{down: nil} }

func (in *inputState) find(id int) int {
	return slices.IndexFunc(in.down, func(p pointer) bool { return p.id == id })
}

// Pointer applies a pointer event. A single pointer orbits, or pans with shift
// or a button other than the primary one. Two touches pinch-zoom about their
// midpoint and pan with it. It returns true when the camera changed.
func (s *Session) Pointer(ev PointerEvent) bool {
	in := &s.in
	i := in.find(ev.ID)
	switch ev.Kind {
	case PointerDown:
		if i >= 0 {
			in.down = slices.Delete(in.down, i, i+1)
		}
		in.down = append(in.down, pointer{
			id: ev.ID, touch: ev.Touch, x: ev.X, y: ev.Y, pan: ev.Mods.Shift || ev.Button != 0,
		})
		return false
	case PointerMove:
		if i < 0 {
			return false
		}
		return s.dragPointer(i, ev)
	case PointerUp, PointerCancel:
		if i < 0 {
			return false
		}
		in.down = slices.Delete(in.down, i, i+1)
		return false
	}
	return false
}

// dragPointer moves pointer i to the event's position and applies the
// gesture it belongs to.
func (s *Session) dragPointer(i int, ev PointerEvent) bool {
	in := &s.in
	p := &in.down[i]
	if !finite2(ev.X, ev.Y) {
		return false
	}
	touches := 0
	for _, q := range in.down {
		if q.touch {
			touches++
		}
	}
	if p.touch && touches >= 2 {
		return s.pinch(i, ev)
	}
	dx, dy := ev.X-p.x, ev.Y-p.y
	p.x, p.y = ev.X, ev.Y
	kind := scene.EventOrbit
	if p.pan {
		kind = scene.EventPan
	}
	s.sc.Apply(scene.Event{Kind: kind, DX: dx, DY: dy, X: 0, Y: 0}, s.vp)
	return true
}

// pinch applies one move of a two-finger gesture. The fingers are the first
// two touches that are down. Moving one finger changes the distance between
// them, which zooms about their midpoint, and the midpoint, which pans.
func (s *Session) pinch(i int, ev PointerEvent) bool {
	in := &s.in
	var touches []int
	for j, q := range in.down {
		if q.touch {
			touches = append(touches, j)
		}
	}
	a, b := touches[0], touches[1]
	if i != a && i != b {
		in.down[i].x, in.down[i].y = ev.X, ev.Y
		return false
	}
	oldA, oldB := in.down[a], in.down[b]
	in.down[i].x, in.down[i].y = ev.X, ev.Y
	newA, newB := in.down[a], in.down[b]

	oldMidX, oldMidY := (oldA.x+oldB.x)/2, (oldA.y+oldB.y)/2
	newMidX, newMidY := (newA.x+newB.x)/2, (newA.y+newB.y)/2
	oldDist := math.Hypot(oldA.x-oldB.x, oldA.y-oldB.y)
	newDist := math.Hypot(newA.x-newB.x, newA.y-newB.y)
	// Pan first, so the content under the old midpoint is under the new one,
	// then zoom about the new midpoint, which keeps that content in place.
	s.sc.Apply(scene.Event{Kind: scene.EventPan, DX: newMidX - oldMidX, DY: newMidY - oldMidY, X: 0, Y: 0}, s.vp)
	if oldDist >= 1 && newDist >= 1 {
		// Fingers apart zoom in: a factor under 1 shrinks the visible extent.
		s.sc.ZoomAt(oldDist/newDist, newMidX, newMidY, s.vp)
	}
	return true
}

// Wheel applies a wheel or trackpad event. Ctrl plus wheel is a pinch and
// zooms about the cursor. A pixel-mode delta that has a horizontal part,
// is fractional or is under 50 px is a trackpad two-finger scroll and pans;
// mouse wheels report larger whole-number steps and zoom about the cursor.
// It returns true when the camera changed.
func (s *Session) Wheel(ev WheelEvent) bool {
	if !finite2(ev.X, ev.Y) || !finite2(ev.DX, ev.DY) {
		return false
	}
	dx, dy := ev.DX, ev.DY
	switch ev.Mode {
	case WheelLines:
		dx, dy = dx*lineHeightPx, dy*lineHeightPx
	case WheelPages:
		dx, dy = dx*pageHeightPx, dy*pageHeightPx
	}
	switch {
	case ev.Mods.Ctrl:
		s.sc.Apply(scene.Event{Kind: scene.EventZoomAt, DX: 0, DY: dy * pinchGain, X: ev.X, Y: ev.Y}, s.vp)
	case ev.Mode == WheelPixels && isTrackpadScroll(dx, dy):
		// Scrolling moves the content with the fingers: the model follows
		// the scroll direction opposite to the delta.
		scale := ev.PixelScale
		if !(scale > 0) || math.IsInf(scale, 0) {
			scale = 1
		}
		s.sc.Apply(scene.Event{Kind: scene.EventPan, DX: -dx * scale, DY: -dy * scale, X: 0, Y: 0}, s.vp)
	default:
		s.sc.Apply(scene.Event{Kind: scene.EventZoomAt, DX: 0, DY: dy, X: ev.X, Y: ev.Y}, s.vp)
	}
	return true
}

// isTrackpadScroll reports whether a pixel-mode wheel delta looks like a
// trackpad two-finger scroll rather than a mouse wheel notch.
func isTrackpadScroll(dx, dy float64) bool {
	return dx != 0 || dy != math.Trunc(dy) || math.Abs(dy) < trackpadMaxDelta
}

func finite2(a, b float64) bool {
	return !math.IsNaN(a) && !math.IsInf(a, 0) && !math.IsNaN(b) && !math.IsInf(b, 0)
}

// keyPresets maps the number keys to the standard views.
var keyPresets = map[string]scene.ViewPreset{
	"1": scene.ViewFront, "2": scene.ViewBack, "3": scene.ViewLeft, "4": scene.ViewRight,
	"5": scene.ViewTop, "6": scene.ViewBottom, "7": scene.ViewIso,
}

// Key applies a key press and reports whether it was a viewer shortcut, so the
// caller can stop the browser acting on it too. Keys held with ctrl, alt or
// meta are left to the browser.
//
//	1 to 7      front, back, left, right, top, bottom, iso
//	f, Home     fit the whole scene
//	p           toggle perspective and orthographic
//	arrows      orbit 15 degrees; with shift, pan
//	+, -        zoom in, out about the screen centre
func (s *Session) Key(ev KeyEvent) bool {
	if ev.Mods.Ctrl || ev.Mods.Alt || ev.Mods.Meta {
		return false
	}
	if preset, ok := keyPresets[ev.Key]; ok {
		s.sc.SetPreset(preset, s.vp.Aspect())
		return true
	}
	cx, cy := s.vp.Width/2, s.vp.Height/2
	switch ev.Key {
	case "f", "F", "Home":
		s.sc.Fit(s.vp.Aspect())
	case "p", "P":
		s.toggleProjection()
	case "ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown":
		s.arrow(ev.Key, ev.Mods.Shift)
	case "+", "=":
		s.sc.Apply(scene.Event{Kind: scene.EventZoomAt, DX: 0, DY: -keyZoomWheel, X: cx, Y: cy}, s.vp)
	case "-", "_":
		s.sc.Apply(scene.Event{Kind: scene.EventZoomAt, DX: 0, DY: keyZoomWheel, X: cx, Y: cy}, s.vp)
	default:
		return false
	}
	return true
}

// arrow orbits by one key step, or pans by one when shifted.
func (s *Session) arrow(key string, pan bool) {
	var dx, dy float64
	switch key {
	case "ArrowLeft":
		dx = -1
	case "ArrowRight":
		dx = 1
	case "ArrowUp":
		dy = -1
	case "ArrowDown":
		dy = 1
	}
	if pan {
		s.sc.Apply(scene.Event{Kind: scene.EventPan, DX: dx * keyPanPx, DY: dy * keyPanPx, X: 0, Y: 0}, s.vp)
		return
	}
	// Orbit drags in pixels at OrbitRadiansPerPixel.
	px := keyOrbitRadians / scene.OrbitRadiansPerPixel
	s.sc.Apply(scene.Event{Kind: scene.EventOrbit, DX: dx * px, DY: dy * px, X: 0, Y: 0}, s.vp)
}

func (s *Session) toggleProjection() {
	if s.sc.Camera.Projection == scene.Orthographic {
		s.sc.SetProjection(scene.Perspective)
		return
	}
	s.sc.SetProjection(scene.Orthographic)
}
