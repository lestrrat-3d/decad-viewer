package session

import (
	"math"
	"slices"

	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
)

// trackBuiltins registers the session's own undoable state, in the order
// restoring needs: the bodies first, then what is derived from them.
func (s *Session) trackBuiltins() {
	s.history.parts = append(s.history.parts,
		part{name: "bodies", t: s.bodiesPart()},
		part{name: "explode", t: s.explodePart()},
		part{name: "selection", t: s.selectionPart()},
		part{name: "appearance", t: s.appearancePart()},
		part{name: "section", t: s.sectionPart()},
		part{name: "measure", t: s.measurePart()},
	)
}

// bodiesPart is the body list: removal, colour and visibility.
func (s *Session) bodiesPart() Part[[]Body] {
	sameMesh := func(u, v Body) bool { return u.Mesh == v.Mesh }
	return Part[[]Body]{
		Snapshotter: func() []Body { return slices.Clone(s.bodies) },
		Equal: func(a, b []Body) bool {
			return slices.EqualFunc(a, b, func(u, v Body) bool {
				return u.Mesh == v.Mesh && u.Color == v.Color && u.Visible == v.Visible && u.Name == v.Name
			})
		},
		Restorer: func(snap []Body) {
			old := s.bodies
			s.bodies = slices.Clone(snap)
			if !slices.EqualFunc(old, s.bodies, sameMesh) {
				s.rebuild()
			}
			if len(s.bodies) > 0 {
				s.sc.Bounds = s.allBounds()
				s.sc.SetCamera(s.sc.Camera)
			}
		},
	}
}

// explodePart is the exploded view's factor and axis.
func (s *Session) explodePart() Part[explodeState] {
	return Part[explodeState]{
		Snapshotter: func() explodeState { return s.explode },
		Equal:       func(a, b explodeState) bool { return a == b },
		Restorer: func(snap explodeState) {
			s.explode = snap
			s.place()
			if len(s.bodies) > 0 {
				s.sc.Bounds = s.allBounds()
				s.sc.SetCamera(s.sc.Camera)
			}
		},
	}
}

// selectionPart is the selected items.
func (s *Session) selectionPart() Part[[]Selection] {
	return Part[[]Selection]{
		Snapshotter: func() []Selection { return slices.Clone(s.selection) },
		Equal:       func(a, b []Selection) bool { return slices.Equal(a, b) },
		Restorer:    func(snap []Selection) { s.selection = slices.Clone(snap) },
	}
}

// appearanceState is the display mode and the background colour.
type appearanceState struct {
	display    drawlist.DisplayMode
	background [4]float32
}

func (s *Session) appearancePart() Part[appearanceState] {
	return Part[appearanceState]{
		Snapshotter: func() appearanceState { return appearanceState{display: s.display, background: s.background} },
		Equal:       func(a, b appearanceState) bool { return a == b },
		Restorer:    func(snap appearanceState) { s.display, s.background = snap.display, snap.background },
	}
}

// samePlane compares planes by bits, because an offset that was never set is
// NaN.
func samePlane(a, b sectionPlane) bool {
	return a.axis == b.axis && a.flip == b.flip && a.animate == b.animate &&
		math.Float64bits(a.offset) == math.Float64bits(b.offset) &&
		math.Float64bits(a.phase) == math.Float64bits(b.phase)
}

// sectionPart is the section tool: its planes and whether it is on.
func (s *Session) sectionPart() Part[sectionState] {
	clone := func(c sectionState) sectionState {
		c.planes = slices.Clone(c.planes)
		return c
	}
	return Part[sectionState]{
		Snapshotter: func() sectionState { return clone(s.section) },
		Equal: func(x, y sectionState) bool {
			return x.on == y.on && x.cur == y.cur && x.bounds == y.bounds && slices.EqualFunc(x.planes, y.planes, samePlane)
		},
		Restorer: func(snap sectionState) {
			s.section = clone(snap)
			s.overlays = map[overlayKey]*drawlist.Overlay{}
		},
	}
}

// measureSnap is the distance tool, its points and the density.
type measureSnap struct {
	tool    MeasureTool
	points  []measurePoint
	density float64
}

func (s *Session) measurePart() Part[measureSnap] {
	return Part[measureSnap]{
		Snapshotter: func() measureSnap {
			m := s.measure
			return measureSnap{tool: m.tool, points: slices.Clone(m.points), density: m.density}
		},
		Equal: func(x, y measureSnap) bool {
			return x.tool == y.tool && x.density == y.density && slices.Equal(x.points, y.points)
		},
		Restorer: func(snap measureSnap) {
			s.measure.tool, s.measure.density = snap.tool, snap.density
			s.measure.points = slices.Clone(snap.points)
			s.measure.overlay = nil
		},
	}
}
