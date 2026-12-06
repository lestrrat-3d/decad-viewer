package session

import (
	"context"
	"fmt"
	"time"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
	"github.com/lestrrat-3d/decad-viewer/internal/measure"
	"github.com/lestrrat-3d/r3"
)

// clearanceTimeout bounds one clearance read. decad's work is capped, but a
// pair of large meshes can still take seconds.
const clearanceTimeout = 20 * time.Second

// clearanceColor is the colour of the closest-point segment and its markers.
var clearanceColor = [4]float32{0.25, 0.9, 0.9, 1}

// clearanceReading is one cached clearance of a pair of meshes.
type clearanceReading struct {
	value measure.Clearance
	err   error
}

type clearanceKey struct{ a, b *decad.MeshBody }

// clearanceState caches decad's clearance by the pair of meshes, and the
// overlay of the last pair drawn.
type clearanceState struct {
	readings map[clearanceKey]clearanceReading
	overlay  *drawlist.Overlay
	built    clearanceKey
}

// clearancePair returns the two bodies whose clearance the page shows: the two
// bodies of a selection that holds exactly two whole bodies, else the bodies of
// the two points of the distance tool when they lie on different bodies. Both
// must be visible closed solids.
func (s *Session) clearancePair() (int, int, bool) {
	a, b := -1, -1
	if len(s.selection) == 2 && s.selection[0].Kind == KindBody && s.selection[1].Kind == KindBody {
		a, b = s.selection[0].Body, s.selection[1].Body
	} else if len(s.measure.points) == 2 {
		a, b = s.measure.points[0].body, s.measure.points[1].body
	}
	if a == b || a < 0 || b < 0 || a >= len(s.bodies) || b >= len(s.bodies) {
		return 0, 0, false
	}
	for _, i := range [2]int{a, b} {
		body := s.bodies[i]
		if !body.Visible || body.Sheet || !body.Source.Report().Closed {
			return 0, 0, false
		}
	}
	return a, b, true
}

// clearanceOf returns decad's clearance of bodies a and b, cached by the pair of meshes.
func (s *Session) clearanceOf(a, b int) (measure.Clearance, error) {
	ma, mb := s.bodies[a].Source, s.bodies[b].Source
	key := clearanceKey{a: ma, b: mb}
	if r, ok := s.clearance.readings[key]; ok {
		return r.value, r.err
	}
	ctx, cancel := context.WithTimeout(context.Background(), clearanceTimeout)
	defer cancel()
	c, err := measure.BodyClearance(ctx, ma, mb)
	if ctx.Err() == nil {
		if s.clearance.readings == nil {
			s.clearance.readings = map[clearanceKey]clearanceReading{}
		}
		s.clearance.readings[key] = clearanceReading{value: c, err: err}
	}
	return c, err
}

// clearanceReadout returns the readout of the pair, or false when there is none.
func (s *Session) clearanceReadout() (Readout, bool) {
	a, b, ok := s.clearancePair()
	if !ok {
		return Readout{Title: "", Rows: nil}, false
	}
	title := fmt.Sprintf("clearance: %s ↔ %s", s.label(Selection{Kind: KindBody, Body: a, Index: 0}), s.label(Selection{Kind: KindBody, Body: b, Index: 0}))
	c, err := s.clearanceOf(a, b)
	if err != nil {
		return Readout{Title: title, Rows: []Row{{
			Name: "error", Value: 0, Unit: "", Bound: 0, Source: srcDecad, Note: err.Error(),
		}}}, true
	}
	note := "decad's least distance between the regions the two meshes enclose; the points are on the tessellations"
	row := func(name string, v float64, bound float64) Row {
		return Row{Name: name, Value: v, Unit: "mm", Bound: bound, Source: srcDecad, Note: note}
	}
	rows := []Row{
		row("distance", c.Distance.Value, c.Distance.Bound),
		row("a x", c.A.X, c.OffSurface), row("a y", c.A.Y, c.OffSurface), row("a z", c.A.Z, c.OffSurface),
		row("b x", c.B.X, c.OffSurface), row("b y", c.B.Y, c.OffSurface), row("b z", c.B.Z, c.OffSurface),
	}
	if c.OffSurface > 0 {
		rows = append(rows, row("off surface", c.OffSurface, 0))
	}
	return Readout{Title: title, Rows: rows}, true
}

// clearanceOverlay returns the closest-point segment and the markers at its ends, built once per pair. Nothing is
// drawn in the exploded view, since the points are those of the assembled bodies.
func (s *Session) clearanceOverlay() *drawlist.Overlay {
	a, b, ok := s.clearancePair()
	if !ok || s.Exploded() {
		return nil
	}
	key := clearanceKey{a: s.bodies[a].Source, b: s.bodies[b].Source}
	if s.clearance.overlay != nil && s.clearance.built == key {
		return s.clearance.overlay
	}
	c, err := s.clearanceOf(a, b)
	if err != nil {
		return nil
	}
	size := max(s.sc.Bounds.Radius()*markerRadiusFraction, 1e-6)
	var segs [][2]r3.Vec
	ends := []r3.Vec{c.A}
	if c.A != c.B {
		ends = append(ends, c.B)
	}
	for _, p := range ends {
		for _, d := range [3]r3.Vec{{X: size, Y: 0, Z: 0}, {X: 0, Y: size, Z: 0}, {X: 0, Y: 0, Z: size}} {
			segs = append(segs, [2]r3.Vec{p.Sub(d), p.Add(d)})
		}
	}
	if c.A != c.B {
		segs = append(segs, [2]r3.Vec{c.A, c.B})
	}
	s.clearance.overlay = drawlist.NewSegmentOverlay(segs, clearanceColor, measureWidthPx, true)
	s.clearance.built = key
	return s.clearance.overlay
}
