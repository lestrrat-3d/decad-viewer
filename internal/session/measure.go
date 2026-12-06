package session

import (
	"context"
	"fmt"
	"math"
	"strconv"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/measure"
	"github.com/lestrrat-3d/r3"
)

// MeasureTool is the active measuring tool.
type MeasureTool uint8

const (
	// MeasureOff is the normal selection behaviour.
	MeasureOff MeasureTool = iota
	// MeasureDistance takes two clicked points and measures between them.
	MeasureDistance
)

// measurePoint is one point of the distance tool and the chord tolerance of the
// body it was picked on, which bounds how far it can be from the source solid.
type measurePoint struct {
	body    int
	p       r3.Vec
	chordMM float64
	snapped bool
}

type measureState struct {
	tool    MeasureTool
	points  []measurePoint
	density float64
	overlay *drawlist.Overlay
}

func (m *measureState) clearPoints() {
	m.points = nil
	m.overlay = nil
}

const (
	// snapTolPx is how close in pixels a click must be to a corner to snap to it.
	snapTolPx = 8
	// markerRadiusFraction is the size of a point marker as a fraction of the
	// scene radius.
	markerRadiusFraction = 0.02
	// measureWidthPx is the width of the dimension line and markers.
	measureWidthPx = 3
)

// distanceNoise is the relative size under which a distance component is
// rounding noise.
const distanceNoise = 1e-9

// measureColor is the colour of the dimension line and the point markers.
var measureColor = [4]float32{1, 0.875, 0, 1}

// toggleMeasure switches the distance tool on or off.
func (s *Session) toggleMeasure() {
	if s.measure.tool == MeasureDistance {
		s.measure.tool = MeasureOff
	} else {
		s.measure.tool = MeasureDistance
	}
	s.measure.clearPoints()
}

// measurePoint takes the click at (x, y) as a measured point: a corner of a
// feature edge if one is within snapTolPx, else the point on the surface under
// the cursor. A third point starts a new measurement. It reports whether a point
// was taken.
func (s *Session) measurePoint(x, y float64) bool {
	ray, ok := s.sc.Camera.Ray(x, y, s.vp)
	if !ok {
		return false
	}
	surface, hasSurface := s.index.RayClip(ray, s.bodyVisible, s.clip())
	if !hasSurface || (s.sectionActive() && surface.Back && !s.bodies[surface.Body].Sheet) {
		return false
	}
	pt := measurePoint{body: surface.Body, p: surface.Point, chordMM: s.bodies[surface.Body].ChordMM, snapped: false}
	depth := math.Inf(1)
	if _, _, fwd, ok := s.sc.Camera.Basis(); ok {
		depth = surface.Point.Sub(s.sc.Camera.Eye).Dot(fwd)
	}
	slack := 3*s.worldPerPixel() + 1e-3*s.sc.Bounds.Radius()
	if v, ok := s.index.Vertex(s.sc.Camera, s.vp, x, y, snapTolPx, depth, slack, s.bodyVisible, s.clip()); ok {
		pt = measurePoint{body: v.Body, p: v.Point, chordMM: s.bodies[v.Body].ChordMM, snapped: true}
	}
	if len(s.measure.points) >= 2 {
		s.measure.points = nil
	}
	s.measure.points = append(s.measure.points, pt)
	s.measure.overlay = nil
	return true
}

// measureOverlay returns the markers and the dimension line of the measured
// points, built once per change.
func (s *Session) measureOverlay() *drawlist.Overlay {
	if len(s.measure.points) == 0 || s.Exploded() {
		return nil
	}
	if s.measure.overlay != nil {
		return s.measure.overlay
	}
	size := max(s.sc.Bounds.Radius()*markerRadiusFraction, 1e-6)
	var segs [][2]r3.Vec
	for _, pt := range s.measure.points {
		for _, d := range [3]r3.Vec{{X: size, Y: 0, Z: 0}, {X: 0, Y: size, Z: 0}, {X: 0, Y: 0, Z: size}} {
			segs = append(segs, [2]r3.Vec{pt.p.Sub(d), pt.p.Add(d)})
		}
	}
	if len(s.measure.points) == 2 {
		segs = append(segs, [2]r3.Vec{s.measure.points[0].p, s.measure.points[1].p})
	}
	s.measure.overlay = drawlist.NewSegmentOverlay(segs, measureColor, measureWidthPx, true)
	return s.measure.overlay
}

// measureCommand runs the measure and density commands.
func (s *Session) measureCommand(name, arg string) error {
	if name == "measure" {
		if err := s.unavailable(name); err != nil {
			return err
		}
	}
	switch name {
	case "measure":
		switch arg {
		case "off":
			s.measure.tool = MeasureOff
			s.measure.clearPoints()
		case "distance":
			s.measure.tool = MeasureDistance
			s.measure.clearPoints()
		case "clear":
			s.measure.clearPoints()
		default:
			return fmt.Errorf("%w: measure wants off, distance or clear, got %q", ErrCommand, arg)
		}
	case "density":
		v, err := strconv.ParseFloat(arg, 64)
		if err != nil || !(v > 0) || math.IsInf(v, 0) {
			return fmt.Errorf("%w: density %q is not a positive number in g/cm3", ErrCommand, arg)
		}
		s.measure.density = v
	}
	return nil
}

// MeasureInfo is the measuring state in State.
type MeasureInfo struct {
	Tool string `json:"tool"`
	// Points are the measured points in mm.
	Points [][3]float64 `json:"points"`
	// Density is the density in g/cm3 used for masses.
	Density float64 `json:"density"`
}

func (s *Session) measureInfo() MeasureInfo {
	info := MeasureInfo{Tool: "off", Points: make([][3]float64, 0, 2), Density: s.measure.density}
	if s.measure.tool == MeasureDistance {
		info.Tool = "distance"
	}
	for _, p := range s.measure.points {
		info.Points = append(info.Points, [3]float64{p.p.X, p.p.Y, p.p.Z})
	}
	return info
}

// Row is one reading in a Readout.
type Row struct {
	Name  string  `json:"name"`
	Value float64 `json:"value"`
	Unit  string  `json:"unit"`
	// Bound is the error bound on Value in the same unit, or 0 when there is none.
	Bound float64 `json:"bound"`
	// Source says where the value comes from: "decad" (decad's reading of the
	// mesh, with its bound), "mesh" (computed from the mesh, off the source
	// solid by the tessellation, see Note) or "points" (from the picked points).
	Source string `json:"source"`
	// Note explains the bound or the approximation in words.
	Note string `json:"note"`
}

// Readout is the readings for one thing the user selected or measured.
type Readout struct {
	Title string `json:"title"`
	Rows  []Row  `json:"rows"`
}

// readouts returns the readings for the distance tool and the selection.
func (s *Session) readouts() []Readout {
	out := make([]Readout, 0, len(s.selection)+1)
	if len(s.measure.points) == 2 && !s.Exploded() {
		out = append(out, s.distanceReadout())
	}
	if r, ok := s.clearanceReadout(); ok {
		out = append(out, r)
	}
	for _, sel := range s.selection {
		if sel.Body < 0 || sel.Body >= len(s.bodies) {
			continue
		}
		switch sel.Kind {
		case KindBody:
			out = append(out, s.bodyReadout(sel))
		case KindFace:
			out = append(out, s.faceReadout(sel))
		case KindEdge:
			out = append(out, s.edgeReadout(sel))
		}
	}
	return out
}

func (s *Session) distanceReadout() Readout {
	a, b := s.measure.points[0], s.measure.points[1]
	d := measure.Between(a.p, b.p)
	bound := a.chordMM + b.chordMM
	note := fmt.Sprintf("points lie on the tessellation, within %.3g mm of the source surface each", max(a.chordMM, b.chordMM))
	if load.IsDisplayMesh(s.bodies[a.body].Magic) || load.IsDisplayMesh(s.bodies[b.body].Magic) {
		bound = 0
		note = "distance between points on the displayed geometry"
	}
	if s.bodies[a.body].Magic == load.UnverifiedDisplayMagic || s.bodies[b.body].Magic == load.UnverifiedDisplayMagic {
		note += "; a display mesh was sent without verification"
	}
	// Points found by casting rays carry rounding noise of about 1e-14 mm, which
	// would show as 1.4e-14 for a component that is really 0. Components far below
	// the bound are rounding, so they read as 0.
	clean := func(v float64) float64 {
		if math.Abs(v) <= distanceNoise*max(1, d.Length) {
			return 0
		}
		return v
	}
	row := func(name string, v float64) Row {
		return Row{Name: name, Value: clean(v), Unit: "mm", Bound: bound, Source: "points", Note: note}
	}
	return Readout{Title: "distance", Rows: []Row{
		row("distance", d.Length), row("dx", d.Delta.X), row("dy", d.Delta.Y), row("dz", d.Delta.Z),
	}}
}

func (s *Session) faceReadout(sel Selection) Readout {
	b := s.bodies[sel.Body]
	if q, ok := s.receivedFaceArea(sel.Body, sel.Index); ok {
		note := "decad's area of the received face"
		if b.Identity.Faces[sel.Index].Kind() == decad.KindFaceted {
			note = "decad's sum of the received facets of the face"
		}
		return Readout{Title: s.label(sel), Rows: []Row{{
			Name: "area", Value: q.Value, Unit: "mm²", Bound: q.Bound, Source: srcDecad, Note: note,
		}}}
	}
	area := measure.FaceArea(b.Mesh, s.faceTriangles(sel))
	note := fmt.Sprintf("area of the tessellation at %.3g mm chord; a curved face is under its true area by about chord/radius", b.ChordMM)
	if load.IsDisplayMesh(b.Magic) {
		note = "area of the triangles in the selected mesh region"
	}
	return Readout{Title: s.label(sel), Rows: []Row{{
		Name: "area", Value: area, Unit: "mm²", Bound: 0, Source: "mesh", Note: note,
	}}}
}

func (s *Session) edgeReadout(sel Selection) Readout {
	b := s.bodies[sel.Body]
	if q, ok := s.receivedEdgeLength(sel.Body, sel.Index); ok {
		return Readout{Title: s.label(sel), Rows: []Row{{
			Name: "length", Value: q.Value, Unit: "mm", Bound: q.Bound, Source: srcDecad, Note: "decad's length of the received edge",
		}}}
	}
	length := measure.ChainLength(b.Mesh, s.chainSegments(sel))
	note := fmt.Sprintf("length of the polyline at %.3g mm chord; a curved edge is under its true length by about chord/radius", b.ChordMM)
	if load.IsDisplayMesh(b.Magic) {
		note = "length of the selected mesh edge chain"
	}
	return Readout{Title: s.label(sel), Rows: []Row{{
		Name: "length", Value: length, Unit: "mm", Bound: 0, Source: "mesh", Note: note,
	}}}
}

// massOf returns decad's mass properties of body i at a density in g/cm³. The
// last reading is kept per body, since decad keeps the integration and only the
// density changes.
func (s *Session) massOf(i int, density float64) (measure.Mass, error) {
	b := &s.bodies[i]
	if b.mass != nil && b.mass.density == density {
		return b.mass.value, b.mass.err
	}
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	m, err := measure.MassProperties(ctx, b.Source, density)
	if ctx.Err() == nil {
		b.mass = &massReading{density: density, value: m, err: err}
	}
	return m, err
}

// bodyProps returns the cached measurement of body i.
func (s *Session) bodyProps(i int) (measure.Body, error) {
	b := &s.bodies[i]
	if b.props != nil {
		return *b.props, nil
	}
	props, err := measure.Measure(b.Source)
	if err != nil {
		return props, err
	}
	b.props = &props
	return props, nil
}

func (s *Session) bodyReadout(sel Selection) Readout {
	b := s.bodies[sel.Body]
	props, err := s.bodyProps(sel.Body)
	if err != nil {
		return Readout{Title: s.label(sel), Rows: []Row{{Name: "error", Value: 0, Unit: "", Bound: 0, Source: "decad", Note: err.Error()}}}
	}
	decadRow := func(name string, q measure.Quantity, unit string) Row {
		return Row{Name: name, Value: q.Value, Unit: unit, Bound: q.Bound, Source: "decad", Note: "decad's reading of the mesh, with its bound"}
	}
	boundRow := func(name string, v float64) Row {
		return Row{Name: name, Value: v, Unit: "mm", Bound: 0, Source: "decad", Note: "exact bounds of the mesh"}
	}
	meshNote := fmt.Sprintf("computed from the tessellation at %.3g mm chord; a curved body is off by about chord/radius", b.ChordMM)
	meshRow := func(name string, v float64, unit string) Row {
		return Row{Name: name, Value: v, Unit: unit, Bound: 0, Source: "mesh", Note: meshNote}
	}
	var rows []Row
	if !s.Exploded() {
		// Bounds are positions of the assembled body.
		rows = append(rows,
			boundRow("min x", props.Min.X), boundRow("min y", props.Min.Y), boundRow("min z", props.Min.Z),
			boundRow("max x", props.Max.X), boundRow("max y", props.Max.Y), boundRow("max z", props.Max.Z))
	}
	rows = append(rows,
		boundRow("size x", props.Max.X-props.Min.X), boundRow("size y", props.Max.Y-props.Min.Y),
		boundRow("size z", props.Max.Z-props.Min.Z),
		decadRow("area", props.Area, "mm²"))
	if props.HasVolume && !b.Sheet {
		rows = append(rows, decadRow("volume", props.Volume, "mm³"))
	}
	if props.HasVolume && !b.Sheet {
		d := s.measure.density
		mass, err := s.massOf(sel.Body, d)
		if err != nil {
			// decad could not read the mesh's moments: keep the mass of its volume and say why the rest is missing.
			mass := meshRow("mass", measure.MassGrams(props.Volume.Value, d), "g")
			mass.Bound = measure.MassGrams(props.Volume.Bound, d)
			mass.Source = srcDecad
			mass.Note = fmt.Sprintf("decad's volume at a uniform %.4g g/cm³", d)
			rows = append(rows, mass, Row{
				Name: "centre and inertia unavailable", Value: 0, Unit: "", Bound: 0, Source: srcDecad, Note: err.Error(),
			})
			return Readout{Title: s.label(sel), Rows: rows}
		}
		note := fmt.Sprintf("decad's reading of the mesh's enclosed region at a uniform %.4g g/cm³, with its bound", d)
		massRow := func(name string, q measure.Quantity, unit string) Row {
			return Row{Name: name, Value: q.Value, Unit: unit, Bound: q.Bound, Source: srcDecad, Note: note}
		}
		rows = append(rows, massRow("mass", mass.Mass, "g"))
		if !s.Exploded() {
			rows = append(rows,
				massRow("centre x", mass.Center[0], "mm"), massRow("centre y", mass.Center[1], "mm"),
				massRow("centre z", mass.Center[2], "mm"))
		}
		rows = append(rows,
			massRow("inertia xx", mass.Inertia.XX, "g·mm²"), massRow("inertia yy", mass.Inertia.YY, "g·mm²"),
			massRow("inertia zz", mass.Inertia.ZZ, "g·mm²"), massRow("inertia xy", mass.Inertia.XY, "g·mm²"),
			massRow("inertia xz", mass.Inertia.XZ, "g·mm²"), massRow("inertia yz", mass.Inertia.YZ, "g·mm²"),
		)
	}
	return Readout{Title: s.label(sel), Rows: rows}
}
