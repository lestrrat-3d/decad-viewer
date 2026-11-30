package session

import (
	"fmt"
	"math"
	"strconv"

	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
	"github.com/lestrrat-3d/decad-viewer/internal/pick"
	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/r3"
)

// sectionState is the clip plane of the section tool: perpendicular to a world
// axis at an offset along it.
type sectionState struct {
	on bool
	// axis is 0, 1 or 2 for x, y or z.
	axis int
	// offset is the plane's position along the axis in mm.
	offset float64
	// flip keeps the part above the plane instead of below it.
	flip bool
	// lo and hi are the scene bounds along the axis, the range of offset.
	lo, hi float64
}

var axisNames = [3]string{"x", "y", "z"}

func axisVec(a int) r3.Vec {
	var v [3]float64
	v[a] = 1
	return r3.Vec{X: v[0], Y: v[1], Z: v[2]}
}

func component(v r3.Vec, a int) float64 { return [3]float64{v.X, v.Y, v.Z}[a] }

// planes returns the plane as a draw section and as a pick clip. Unflipped, the
// part with coordinate at most offset stays: normal -e, D = -offset. Flipped,
// the part at or above it stays: normal +e, D = offset.
func (s sectionState) planes() (drawlist.Section, pick.Clip) {
	n, d := axisVec(s.axis).Scale(-1), -s.offset
	if s.flip {
		n, d = axisVec(s.axis), s.offset
	}
	return drawlist.Section{Normal: n, D: d}, pick.Clip{Normal: n, D: d}
}

// fit refreshes the offset range from the scene bounds and moves the offset
// into it. An offset that was never set is the middle.
func (s *sectionState) fit(b scene.Bounds) {
	s.lo, s.hi = component(b.Min, s.axis), component(b.Max, s.axis)
	if !(s.offset >= s.lo && s.offset <= s.hi) {
		s.offset = (s.lo + s.hi) / 2
	}
}

// SetSection turns the section on or off.
func (s *Session) SetSection(on bool) {
	s.section.on = on
	s.section.fit(s.allBounds())
	s.overlays = map[overlayKey]*drawlist.Overlay{}
}

// SetSectionAxis puts the plane perpendicular to axis 0 (x), 1 (y) or 2 (z) at
// the middle of the scene. An axis outside 0 to 2 is ignored.
func (s *Session) SetSectionAxis(axis int) {
	if axis < 0 || axis > 2 {
		return
	}
	s.section.axis = axis
	s.section.offset = math.NaN()
	s.section.fit(s.allBounds())
}

// SetSectionOffset moves the plane to offset mm along its axis, clamped to the
// scene bounds. A value that is not finite is ignored.
func (s *Session) SetSectionOffset(offset float64) {
	if math.IsNaN(offset) || math.IsInf(offset, 0) {
		return
	}
	s.section.fit(s.allBounds())
	s.section.offset = max(s.section.lo, min(s.section.hi, offset))
}

// FlipSection keeps the other side of the plane.
func (s *Session) FlipSection() { s.section.flip = !s.section.flip }

// clip returns the pick clip for the active section, or nil.
func (s *Session) clip() *pick.Clip {
	if !s.section.on {
		return nil
	}
	_, c := s.section.planes()
	return &c
}

// SectionInfo is the section state in State.
type SectionInfo struct {
	On     bool    `json:"on"`
	Axis   string  `json:"axis"`
	Offset float64 `json:"offset"`
	Min    float64 `json:"min"`
	Max    float64 `json:"max"`
	Flip   bool    `json:"flip"`
}

func (s *Session) sectionInfo() SectionInfo {
	offset := s.section.offset
	if !finiteAll(offset) {
		offset = 0 // nothing is loaded yet, so there is no middle to start at
	}
	return SectionInfo{
		On: s.section.on, Axis: axisNames[s.section.axis], Offset: offset,
		Min: s.section.lo, Max: s.section.hi, Flip: s.section.flip,
	}
}

// sectionCommand runs the section commands.
func (s *Session) sectionCommand(name, arg string) error {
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
		a := -1
		for i, n := range axisNames {
			if n == arg {
				a = i
			}
		}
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
	}
	return nil
}
