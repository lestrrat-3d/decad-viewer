package session

import (
	"fmt"
	"math"
	"slices"

	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/measure"
	"github.com/lestrrat-3d/decad-viewer/internal/pick"
	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/r3"
)

// Kind is what a selection names.
type Kind uint8

const (
	// KindBody is a whole body.
	KindBody Kind = iota
	// KindFace is a face of a body, as the mesh defines faces (see
	// meshprep.Mesh.TriFace).
	KindFace
	// KindEdge is a feature edge chain of a body (see meshprep.Mesh.EdgeChain).
	KindEdge
)

// String returns the kind's name, as the page shows it.
func (k Kind) String() string {
	switch k {
	case KindBody:
		return "body"
	case KindFace:
		return "face"
	case KindEdge:
		return "edge"
	}
	return "unknown"
}

// Selection names one selected or hovered item. Index is the face id or the
// chain id, and 0 for a body.
type Selection struct {
	Kind  Kind
	Body  int
	Index int
}

// PickMode is what a click or hover can select.
type PickMode uint8

const (
	// PickAuto selects the edge near the cursor, else the face under it.
	PickAuto PickMode = iota
	// PickBody selects whole bodies.
	PickBody
	// PickFace selects faces.
	PickFace
	// PickEdge selects feature edges.
	PickEdge
)

var pickModeNames = map[string]PickMode{"auto": PickAuto, "body": PickBody, "face": PickFace, "edge": PickEdge}

func (m PickMode) String() string {
	for name, v := range pickModeNames {
		if v == m {
			return name
		}
	}
	return "auto"
}

// noSurface is the zero hit returned when nothing is under the pixel.
var noSurface = pick.Hit{Body: 0, Triangle: 0, Face: 0, Back: false, T: 0, Point: r3.Vec{X: 0, Y: 0, Z: 0}}

var noLastPick = LastPick{
	Body: 0, Triangle: 0, Point: r3.Vec{X: 0, Y: 0, Z: 0}, Selected: Selection{Kind: KindBody, Body: 0, Index: 0},
}

// LastPick is the surface a click last met, whatever the pick mode selected.
type LastPick struct {
	// Body and Triangle name the triangle: the body index and the index in the
	// mesh's Indices, three per triangle.
	Body, Triangle int
	// Point is the hit point in world mm.
	Point r3.Vec
	// Selected is what the click selected.
	Selected Selection
}

const (
	// edgeTolPx is how close in pixels the cursor must be to pick an edge.
	edgeTolPx = 6
)

// bodyVisible reports whether body i can be picked.
func (s *Session) bodyVisible(i int) bool { return i >= 0 && i < len(s.bodies) && s.bodies[i].Visible }

// PickAt returns what the pixel (x, y) selects under the pick mode, the
// triangle under it, and whether anything was found.
func (s *Session) PickAt(x, y float64) (sel Selection, surface pick.Hit, hasSurface, found bool) {
	ray, ok := s.sc.Camera.Ray(x, y, s.vp)
	if !ok {
		return Selection{Kind: KindBody, Body: 0, Index: 0}, surface, false, false
	}
	surface, hasSurface = s.index.RayClip(ray, s.bodyVisible, s.clip())
	if hasSurface && s.sectionActive() && surface.Back && !s.bodies[surface.Body].Sheet {
		// Through a cut solid the ray meets an inner face: the pixel shows the
		// cut surface, which is not selectable.
		return Selection{Kind: KindBody, Body: 0, Index: 0}, noSurface, false, false
	}
	if s.mode == PickAuto || s.mode == PickEdge {
		if e, ok := s.edgeAt(x, y, surface, hasSurface); ok {
			return Selection{Kind: KindEdge, Body: e.Body, Index: e.Chain}, surface, hasSurface, true
		}
	}
	if !hasSurface || s.mode == PickEdge {
		return Selection{Kind: KindBody, Body: 0, Index: 0}, surface, hasSurface, false
	}
	if s.mode == PickBody {
		return Selection{Kind: KindBody, Body: surface.Body, Index: 0}, surface, true, true
	}
	return Selection{Kind: KindFace, Body: surface.Body, Index: surface.Face}, surface, true, true
}

// edgeAt finds the visible feature edge nearest to the pixel.
func (s *Session) edgeAt(x, y float64, surface pick.Hit, hasSurface bool) (pick.EdgeHit, bool) {
	depth := math.Inf(1)
	if hasSurface {
		if _, _, fwd, ok := s.sc.Camera.Basis(); ok {
			depth = surface.Point.Sub(s.sc.Camera.Eye).Dot(fwd)
		}
	}
	// An edge lies on its surface, so allow a little depth slack: a few pixels
	// of world size, and a thousandth of the scene.
	slack := 3*s.worldPerPixel() + 1e-3*s.sc.Bounds.Radius()
	return s.index.Edge(s.sc.Camera, s.vp, x, y, edgeTolPx, depth, slack, s.bodyVisible, s.clip())
}

// worldPerPixel returns the mm one pixel covers at the target.
func (s *Session) worldPerPixel() float64 {
	c := s.sc.Camera
	if c.Projection == scene.Orthographic {
		return 2 * c.HalfHeight / s.vp.Height
	}
	return 2 * c.Distance() * math.Tan(c.FovY/2) / s.vp.Height
}

// click selects what is under the pixel. Without shift or ctrl it replaces the
// selection, and a click on nothing clears it. With shift or ctrl it toggles
// the item and a click on nothing changes nothing. It reports whether the
// selection changed.
func (s *Session) click(x, y float64, m Mods) bool {
	if s.measure.tool == MeasureDistance && !s.Exploded() {
		return s.measurePoint(x, y)
	}
	sel, surface, hasSurface, found := s.PickAt(x, y)
	s.last, s.hasLast = noLastPick, false
	if hasSurface {
		s.last = LastPick{Body: surface.Body, Triangle: surface.Triangle, Point: surface.Point, Selected: sel}
		s.hasLast = true
	}
	multi := m.Shift || m.Ctrl || m.Meta
	before := slices.Clone(s.selection)
	switch {
	case !found && !multi:
		s.selection = nil
	case !found:
	case !multi:
		s.selection = []Selection{sel}
	default:
		if i := slices.Index(s.selection, sel); i >= 0 {
			s.selection = slices.Delete(s.selection, i, i+1)
		} else {
			s.selection = append(s.selection, sel)
		}
	}
	return !slices.Equal(before, s.selection)
}

// LastPick returns the surface the last click met, if it met one.
func (s *Session) LastPick() (LastPick, bool) { return s.last, s.hasLast }

// Selection returns the selected items in the order they were picked.
func (s *Session) Selection() []Selection { return slices.Clone(s.selection) }

// Hover returns the item under the cursor.
func (s *Session) Hover() (Selection, bool) { return s.hover, s.hasHover }

// SetPickMode sets what clicks and hovers select and clears the hover.
func (s *Session) SetPickMode(m PickMode) {
	s.mode = m
	s.hasHover = false
	s.hoverDirty = s.hoverValid
}

// PointerLeave tells the session the cursor left the canvas.
func (s *Session) PointerLeave() {
	s.hoverValid = false
	s.hoverDirty = false
	s.hasHover = false
}

// resolveHover picks under the last cursor position if it moved since the
// last frame.
func (s *Session) resolveHover() {
	// A wheel zoom or a key moves the view under a resting cursor. While a
	// pointer is down the view is being dragged, and picking waits for release.
	if s.hoverValid && len(s.in.down) == 0 && s.sc.Camera != s.hoverCamera {
		s.hoverDirty = true
	}
	if !s.hoverDirty {
		return
	}
	s.hoverDirty = false
	s.hoverCamera = s.sc.Camera
	sel, surface, hasSurface, found := s.PickAt(s.hoverX, s.hoverY)
	s.hover, s.hasHover = sel, found
	s.hoverPoint, s.hoverHasPoint = surface.Point, hasSurface
}

// ClearSelection empties the selection.
func (s *Session) ClearSelection() { s.selection = nil }

// label names a selection for the page.
func (s *Session) label(sel Selection) string {
	name := fmt.Sprintf("body %d", sel.Body+1)
	if sel.Body >= 0 && sel.Body < len(s.bodies) {
		name = s.bodies[sel.Body].Name
		if s.bodies[sel.Body].Magic == load.UnverifiedDisplayMagic {
			label := "unverified"
			if s.bodies[sel.Body].Sheet {
				label = "sheet"
			}
			name += " (" + label + ")"
		}
	}
	if sel.Kind == KindBody {
		return name
	}
	if id := s.bodies[sel.Body].Identity; id != nil && sel.Kind == KindFace && sel.Index < len(id.Faces) {
		return fmt.Sprintf("%s: %s %d (%s)", name, sel.Kind, sel.Index+1, measure.SurfaceName(id.Faces[sel.Index].Kind()))
	}
	return fmt.Sprintf("%s: %s %d", name, sel.Kind, sel.Index+1)
}

// selectionBounds returns the box of the selected items.
func (s *Session) selectionBounds(sels []Selection) (scene.Bounds, bool) {
	var out scene.Bounds
	have := false
	add := func(p r3.Vec) {
		if !have {
			out, have = scene.Bounds{Min: p, Max: p}, true
			return
		}
		out = out.Union(scene.Bounds{Min: p, Max: p})
	}
	for _, sel := range sels {
		if sel.Body < 0 || sel.Body >= len(s.bodies) {
			continue
		}
		m := s.bodies[sel.Body].Mesh
		off := s.offset(sel.Body)
		world := func(p []float32) r3.Vec {
			return r3.Vec{X: float64(p[0]) + m.Origin.X + off.X, Y: float64(p[1]) + m.Origin.Y + off.Y, Z: float64(p[2]) + m.Origin.Z + off.Z}
		}
		switch sel.Kind {
		case KindBody:
			add(m.Min.Add(off))
			add(m.Max.Add(off))
		case KindFace:
			for _, t := range s.faceTriangles(sel) {
				for _, v := range m.Indices[3*t : 3*t+3] {
					add(world(m.Positions[3*v : 3*v+3]))
				}
			}
		case KindEdge:
			for _, k := range s.chainSegments(sel) {
				add(world(m.EdgeSegments[6*k : 6*k+3]))
				add(world(m.EdgeSegments[6*k+3 : 6*k+6]))
			}
		}
	}
	return out, have
}

// faceTriangles returns the triangle numbers of a face selection.
func (s *Session) faceTriangles(sel Selection) []int {
	m := s.bodies[sel.Body].Mesh
	var out []int
	for t, f := range m.TriFace {
		if int(f) == sel.Index {
			out = append(out, t)
		}
	}
	return out
}

// chainSegments returns the segment numbers of an edge selection.
func (s *Session) chainSegments(sel Selection) []int {
	m := s.bodies[sel.Body].Mesh
	var out []int
	for k, c := range m.EdgeChain {
		if int(c) == sel.Index {
			out = append(out, k)
		}
	}
	return out
}

// overlayFor returns the highlight overlay for a selection, building it once.
func (s *Session) overlayFor(sel Selection, colour [4]float32) *drawlist.Overlay {
	key := overlayKey{sel: sel, colour: colour}
	if o, ok := s.overlays[key]; ok {
		return o
	}
	var o *drawlist.Overlay
	switch sel.Kind {
	case KindBody:
		n := len(s.bodies[sel.Body].Mesh.Indices) / 3
		all := make([]int, n)
		for i := range all {
			all[i] = i
		}
		o = s.builder.NewTriangleOverlay(sel.Body, all, colour)
	case KindFace:
		o = s.builder.NewTriangleOverlay(sel.Body, s.faceTriangles(sel), colour)
	case KindEdge:
		edge := colour
		edge[3] = 1
		o = s.builder.NewLineOverlay(sel.Body, s.chainSegments(sel), edge)
	}
	s.overlays[key] = o
	return o
}

// overlayKey identifies a built overlay.
type overlayKey struct {
	sel    Selection
	colour [4]float32
}

// overlayList returns the overlays for the hover and the selection.
func (s *Session) overlayList() []*drawlist.Overlay {
	var out []*drawlist.Overlay
	add := func(sel Selection, colour [4]float32) {
		if sel.Body < 0 || sel.Body >= len(s.bodies) {
			return
		}
		if o := s.overlayFor(sel, colour); o != nil {
			out = append(out, o)
		}
	}
	if s.hasHover && !slices.Contains(s.selection, s.hover) {
		add(s.hover, drawlist.HoverColor)
	}
	for _, sel := range s.selection {
		add(sel, drawlist.SelectColor)
	}
	return out
}
