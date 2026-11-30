package session

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
	"github.com/lestrrat-3d/decad-viewer/internal/pick"
	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/r3"
)

// sectionPlane is one clip plane of the section tool: perpendicular to a world
// axis at an offset along it.
type sectionPlane struct {
	// axis is 0, 1 or 2 for x, y or z.
	axis int
	// offset is the plane's position along the axis in mm.
	offset float64
	// flip keeps the part above the plane instead of below it.
	flip bool
	// animate sweeps the offset back and forth through the scene bounds along
	// the axis, SweepSeconds each way.
	animate bool
	// phase is the sweep position in [0, 2): 0 to 1 is the way up the range and
	// 1 to 2 the way down.
	phase float64
}

// SweepSeconds is how long an animated plane takes to cross the scene bounds.
const SweepSeconds = 4

// maxAdvance is the longest step Advance takes at once, so a page that was in
// the background does not make the plane jump.
const maxAdvance = time.Second

// sectionState is the section tool: its planes, which of them the section
// commands change, and the range the offsets live in. The kept part is the
// intersection of every plane's kept side. It is a plain value, so it is easy to
// snapshot: copy the value and clone the planes slice.
type sectionState struct {
	on     bool
	planes []sectionPlane
	// cur is the plane the section commands change.
	cur int
	// bounds is the range of the offsets: the assembled bounds of the bodies,
	// which the exploded view does not change.
	bounds scene.Bounds
}

// newSectionState returns the state of a session that has not used the section:
// one plane on x whose offset is not yet set.
func newSectionState() sectionState {
	return sectionState{
		on: false, planes: []sectionPlane{{axis: 0, offset: math.NaN(), flip: false, animate: false, phase: 0}},
		cur: 0, bounds: scene.Bounds{Min: r3.Vec{X: 0, Y: 0, Z: 0}, Max: r3.Vec{X: 0, Y: 0, Z: 0}},
	}
}

var axisNames = [3]string{"x", "y", "z"}

func axisVec(a int) r3.Vec {
	var v [3]float64
	v[a] = 1
	return r3.Vec{X: v[0], Y: v[1], Z: v[2]}
}

func component(v r3.Vec, a int) float64 { return [3]float64{v.X, v.Y, v.Z}[a] }

// span returns the range of offsets along axis.
func (s sectionState) span(axis int) (lo, hi float64) {
	return component(s.bounds.Min, axis), component(s.bounds.Max, axis)
}

// current returns the plane the commands change.
func (s *sectionState) current() *sectionPlane { return &s.planes[s.cur] }

// section returns the plane as a draw section and as a pick clip. Unflipped, the
// part with coordinate at most offset stays: normal -e, D = -offset. Flipped,
// the part at or above it stays: normal +e, D = offset.
func (p sectionPlane) section() (drawlist.Section, pick.Clip) {
	n, d := axisVec(p.axis).Scale(-1), -p.offset
	if p.flip {
		n, d = axisVec(p.axis), p.offset
	}
	return drawlist.Section{Normal: n, D: d}, pick.Clip{Normal: n, D: d}
}

// sections returns the planes as draw sections and as pick clips.
func (s sectionState) sections() ([]drawlist.Section, pick.ClipSet) {
	draw := make([]drawlist.Section, len(s.planes))
	clips := make(pick.ClipSet, len(s.planes))
	for i, p := range s.planes {
		draw[i], clips[i] = p.section()
	}
	return draw, clips
}

// phaseOf returns the sweep phase that puts the plane at its offset on the way
// up the range.
func (s sectionState) phaseOf(p sectionPlane) float64 {
	lo, hi := s.span(p.axis)
	if !(hi > lo) || !(p.offset >= lo && p.offset <= hi) {
		return 0
	}
	return (p.offset - lo) / (hi - lo)
}

// fit sets the offset range from the bounds and moves every offset that is not
// inside it to the middle. An offset that was never set is the middle.
func (s *sectionState) fit(b scene.Bounds) {
	s.bounds = b
	for i := range s.planes {
		p := &s.planes[i]
		lo, hi := s.span(p.axis)
		if !(p.offset >= lo && p.offset <= hi) {
			p.offset = (lo + hi) / 2
			p.phase = s.phaseOf(*p)
		}
	}
}

// advance moves every animated plane by dt and reports whether any moved. A
// plane's offset is the triangle wave of its phase over the range along its
// axis.
func (s *sectionState) advance(dt time.Duration) bool {
	if dt <= 0 {
		return false
	}
	step := min(dt, maxAdvance).Seconds() / SweepSeconds
	moved := false
	for i := range s.planes {
		p := &s.planes[i]
		lo, hi := s.span(p.axis)
		if !p.animate || !(hi > lo) {
			continue
		}
		p.phase = math.Mod(p.phase+step, 2)
		pos := p.phase
		if pos > 1 {
			pos = 2 - pos
		}
		p.offset = lo + (hi-lo)*pos
		moved = true
	}
	return moved
}

// animating reports whether a visible plane is being swept.
func (s sectionState) animating() bool {
	if !s.on {
		return false
	}
	for _, p := range s.planes {
		if lo, hi := s.span(p.axis); p.animate && hi > lo {
			return true
		}
	}
	return false
}

// SetSection turns the section on or off.
func (s *Session) SetSection(on bool) {
	s.section.on = on
	s.section.fit(s.restBounds())
	s.overlays = map[overlayKey]*drawlist.Overlay{}
}

// SetSectionAxis puts the current plane perpendicular to axis 0 (x), 1 (y) or 2
// (z) at the middle of the scene. An axis outside 0 to 2 is ignored.
func (s *Session) SetSectionAxis(axis int) {
	if axis < 0 || axis > 2 {
		return
	}
	p := s.section.current()
	p.axis = axis
	p.offset = math.NaN()
	s.section.fit(s.restBounds())
}

// SetSectionOffset moves the current plane to offset mm along its axis, clamped
// to the scene bounds. A value that is not finite is ignored. An animated plane
// goes on sweeping from there.
func (s *Session) SetSectionOffset(offset float64) {
	if math.IsNaN(offset) || math.IsInf(offset, 0) {
		return
	}
	s.section.fit(s.restBounds())
	p := s.section.current()
	lo, hi := s.section.span(p.axis)
	p.offset = max(lo, min(hi, offset))
	p.phase = s.section.phaseOf(*p)
}

// FlipSection keeps the other side of the current plane.
func (s *Session) FlipSection() { s.section.current().flip = !s.section.current().flip }

// AddSectionPlane adds a plane perpendicular to axis 0 (x), 1 (y) or 2 (z) at
// the middle of the scene, keeping the part below it, and makes it the current
// plane. It reports false when axis is out of range or there are already
// drawlist.MaxSections planes.
func (s *Session) AddSectionPlane(axis int) bool {
	if axis < 0 || axis > 2 || len(s.section.planes) >= drawlist.MaxSections {
		return false
	}
	s.section.planes = append(s.section.planes, sectionPlane{
		axis: axis, offset: math.NaN(), flip: false, animate: false, phase: 0,
	})
	s.section.cur = len(s.section.planes) - 1
	s.section.fit(s.restBounds())
	return true
}

// RemoveSectionPlane removes plane i. It reports false when i is out of range or
// is the only plane. The current plane stays the same plane, or the one before
// it when it was removed.
func (s *Session) RemoveSectionPlane(i int) bool {
	if i < 0 || i >= len(s.section.planes) || len(s.section.planes) == 1 {
		return false
	}
	s.section.planes = slices.Delete(s.section.planes, i, i+1)
	if s.section.cur > i || s.section.cur == len(s.section.planes) {
		s.section.cur--
	}
	return true
}

// SelectSectionPlane makes plane i the one the section commands change. It
// reports false when i is out of range.
func (s *Session) SelectSectionPlane(i int) bool {
	if i < 0 || i >= len(s.section.planes) {
		return false
	}
	s.section.cur = i
	return true
}

// AnimateSection sets whether the current plane sweeps through the scene bounds.
// The sweep starts from the plane's offset, going up the range.
func (s *Session) AnimateSection(on bool) {
	p := s.section.current()
	if on && !p.animate {
		p.phase = s.section.phaseOf(*p)
	}
	p.animate = on
}

// Advance moves the animated section planes on by dt, which is the time since
// the last frame, and reports whether anything moved so the caller draws again.
// A step is at most one second. Nothing moves while the section is off.
func (s *Session) Advance(dt time.Duration) bool {
	if !s.sectionActive() || !s.section.advance(dt) {
		return false
	}
	s.hoverDirty = s.hoverValid
	return true
}

// Animating reports whether a section plane is being swept, so the caller keeps
// asking for frames and calling Advance.
func (s *Session) Animating() bool { return !s.Exploded() && s.section.animating() }

// clip returns the pick clip for the active section, or nil.
func (s *Session) clip() pick.Keeper {
	if !s.sectionActive() {
		return nil
	}
	_, clips := s.section.sections()
	return clips
}

// SectionInfo is the current section plane in State.
type SectionInfo struct {
	On     bool    `json:"on"`
	Axis   string  `json:"axis"`
	Offset float64 `json:"offset"`
	Min    float64 `json:"min"`
	Max    float64 `json:"max"`
	Flip   bool    `json:"flip"`
}

// PlaneInfo is one section plane in State.
type PlaneInfo struct {
	Axis    string  `json:"axis"`
	Offset  float64 `json:"offset"`
	Min     float64 `json:"min"`
	Max     float64 `json:"max"`
	Flip    bool    `json:"flip"`
	Animate bool    `json:"animate"`
}

// PlanesInfo is every section plane in State: Current is the plane the section
// commands change and Max the most planes there can be.
type PlanesInfo struct {
	Current int         `json:"current"`
	Max     int         `json:"max"`
	Planes  []PlaneInfo `json:"planes"`
}

func (s *Session) sectionInfo() SectionInfo {
	p := s.section.planes[s.section.cur]
	lo, hi := s.section.span(p.axis)
	return SectionInfo{
		On: s.section.on, Axis: axisNames[p.axis], Offset: finiteOrZero(p.offset), Min: lo, Max: hi, Flip: p.flip,
	}
}

func (s *Session) planesInfo() PlanesInfo {
	out := PlanesInfo{Current: s.section.cur, Max: drawlist.MaxSections, Planes: make([]PlaneInfo, 0, len(s.section.planes))}
	for _, p := range s.section.planes {
		lo, hi := s.section.span(p.axis)
		out.Planes = append(out.Planes, PlaneInfo{
			Axis: axisNames[p.axis], Offset: finiteOrZero(p.offset), Min: lo, Max: hi, Flip: p.flip, Animate: p.animate,
		})
	}
	return out
}

// finiteOrZero returns v, or 0 when nothing is loaded yet and there is no
// middle to start at.
func finiteOrZero(v float64) float64 {
	if !finiteAll(v) {
		return 0
	}
	return v
}

// sectionCommand runs the section commands.
func (s *Session) sectionCommand(name, arg string) error {
	if err := s.unavailable(name); err != nil {
		return err
	}
	switch name {
	case "section":
		switch arg {
		case "on", "off":
			s.SetSection(arg == "on")
		case "toggle":
			s.SetSection(!s.section.on)
		default:
			return fmt.Errorf("%w: section wants on, off or toggle, got %q", ErrCommand, arg)
		}
	case "section-axis":
		a := slices.Index(axisNames[:], arg)
		if a < 0 {
			return fmt.Errorf("%w: unknown axis %q", ErrCommand, arg)
		}
		s.SetSectionAxis(a)
	case "section-offset":
		v, err := strconv.ParseFloat(arg, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("%w: section offset %q is not a finite number", ErrCommand, arg)
		}
		s.SetSectionOffset(v)
	case "section-flip":
		s.FlipSection()
	case "section-add":
		a := slices.Index(axisNames[:], arg)
		if a < 0 {
			return fmt.Errorf("%w: unknown axis %q", ErrCommand, arg)
		}
		if !s.AddSectionPlane(a) {
			return fmt.Errorf("%w: a section has at most %d planes", ErrCommand, drawlist.MaxSections)
		}
	case "section-remove":
		i, err := strconv.Atoi(arg)
		if err != nil || !s.RemoveSectionPlane(i) {
			return fmt.Errorf("%w: no section plane %q to remove, or it is the only one", ErrCommand, arg)
		}
	case "section-select":
		i, err := strconv.Atoi(arg)
		if err != nil || !s.SelectSectionPlane(i) {
			return fmt.Errorf("%w: no section plane %q", ErrCommand, arg)
		}
	case "section-animate":
		switch arg {
		case "on", "off":
			s.AnimateSection(arg == "on")
		case "toggle":
			s.AnimateSection(!s.section.current().animate)
		default:
			return fmt.Errorf("%w: section-animate wants on, off or toggle, got %q", ErrCommand, arg)
		}
	}
	return nil
}
