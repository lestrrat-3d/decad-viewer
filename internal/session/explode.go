package session

import (
	"errors"
	"fmt"
	"math"
	"strconv"

	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/r3"
)

// ErrExploded marks a command that needs the assembled scene and is refused
// while the exploded view is on. It is always wrapped in ErrCommand.
var ErrExploded = errors.New("unavailable in the exploded view; leave it with explode 0")

// explodeRadial is the explode axis value for "away from the scene centre".
const explodeRadial = -1

// explodeState is the exploded view: a factor and the direction bodies move
// in. It is a plain value, so it is easy to snapshot.
type explodeState struct {
	// factor scales each body's displacement; 0 is the assembled scene.
	factor float64
	// axis is explodeRadial, or 0, 1, 2 to move bodies along x, y or z only.
	axis int
}

// explodeAxisNames are the names of the explode axes in commands and State.
var explodeAxisNames = [...]string{"radial", "x", "y", "z"}

func (e explodeState) axisName() string { return explodeAxisNames[e.axis+1] }

// restBounds returns the union of the bodies' bounds where they are placed,
// before any explode offset.
func (s *Session) restBounds() scene.Bounds {
	var out scene.Bounds
	for i, b := range s.bodies {
		box := scene.Bounds{Min: b.Mesh.Min, Max: b.Mesh.Max}
		if i == 0 {
			out = box
		} else {
			out = out.Union(box)
		}
	}
	return out
}

// offset returns the explode displacement of body i.
func (s *Session) offset(i int) r3.Vec {
	if i >= 0 && i < len(s.offsets) {
		return s.offsets[i]
	}
	return r3.Vec{X: 0, Y: 0, Z: 0}
}

// place computes the body offsets for the current explode state and gives the
// pick index and the draw style the same offsets. Mesh data is not touched.
func (s *Session) place() {
	s.offsets = nil
	if len(s.bodies) > 0 && s.explode.factor > 0 {
		centres := make([]r3.Vec, len(s.bodies))
		for i, b := range s.bodies {
			centres[i] = scene.Bounds{Min: b.Mesh.Min, Max: b.Mesh.Max}.Center()
		}
		var axis *r3.Vec
		if s.explode.axis != explodeRadial {
			v := axisVec(s.explode.axis)
			axis = &v
		}
		s.offsets = scene.ExplodeOffsets(centres, s.restBounds().Center(), s.explode.factor, axis)
	}
	s.index = s.baseIndex.WithOffsets(s.offsets)
}

// Exploded reports whether the exploded view is on, which is a special mode:
// the bodies are away from their places, so what assumes the assembled scene is
// off. Measuring (the distance tool and its readout and overlay), the section
// (planes, caps, the sweep) and the position readings of a body (its bounds and
// centre) are unavailable. Nothing is cleared: the measured points, the planes
// and the tool's state wait and come back when the factor returns to zero.
// Picking, selection, highlights and the camera work as usual.
func (s *Session) Exploded() bool { return s.explode.factor > 0 }

// sectionActive reports whether the section cuts: it is on and the scene is
// assembled.
func (s *Session) sectionActive() bool { return s.section.on && !s.Exploded() }

// unavailable returns the error for a command the exploded view turns off.
func (s *Session) unavailable(name string) error {
	if !s.Exploded() {
		return nil
	}
	return fmt.Errorf("%w: %s is %w", ErrCommand, name, ErrExploded)
}

// replace is place plus what depends on the offsets: the scene bounds, the clip
// distances and the section range follow the displaced bodies. Measured points
// stay as they are; they are hidden while the mode lasts.
func (s *Session) replace() {
	s.place()
	s.hasHover, s.hasLast = false, false
	s.hoverDirty = s.hoverValid
	if len(s.bodies) > 0 {
		s.sc.Bounds = s.allBounds()
		s.section.fit(s.restBounds())
		s.sc.SetCamera(s.sc.Camera)
	}
}

// SetExplode sets the explode factor: each body moves factor times its centre's
// displacement from the scene centre. The factor is clamped to
// [0, scene.MaxExplodeFactor]; a value that is not finite is ignored.
func (s *Session) SetExplode(factor float64) {
	if math.IsNaN(factor) || math.IsInf(factor, 0) {
		return
	}
	s.explode.factor = max(0, min(scene.MaxExplodeFactor, factor))
	s.replace()
}

// SetExplodeAxis sets the explode direction: -1 for away from the scene centre,
// or 0, 1, 2 for along x, y or z only. Any other value is ignored.
func (s *Session) SetExplodeAxis(axis int) {
	if axis < explodeRadial || axis > 2 {
		return
	}
	s.explode.axis = axis
	s.replace()
}

// ExplodeInfo is the exploded view in State.
type ExplodeInfo struct {
	// Active is true while the exploded view is on (Factor above zero), which
	// turns off measuring, the section and position readings.
	Active bool    `json:"active"`
	Factor float64 `json:"factor"`
	Axis   string  `json:"axis"`
	Max    float64 `json:"max"`
}

func (s *Session) explodeInfo() ExplodeInfo {
	return ExplodeInfo{Active: s.Exploded(), Factor: s.explode.factor, Axis: s.explode.axisName(), Max: scene.MaxExplodeFactor}
}

// explodeCommand runs the explode and explode-axis commands.
func (s *Session) explodeCommand(name, arg string) error {
	switch name {
	case "explode":
		v, err := strconv.ParseFloat(arg, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("%w: explode factor %q is not a finite number", ErrCommand, arg)
		}
		s.SetExplode(v)
	case "explode-axis":
		for i, n := range explodeAxisNames {
			if n == arg {
				s.SetExplodeAxis(i - 1)
				return nil
			}
		}
		return fmt.Errorf("%w: unknown explode axis %q", ErrCommand, arg)
	}
	return nil
}
