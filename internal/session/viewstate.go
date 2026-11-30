package session

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"slices"

	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/r3"
)

// ViewFormat and ViewVersion identify a saved view.
const (
	ViewFormat  = "decad-viewer-view"
	ViewVersion = 1
)

// MaxViewBytes is the largest saved view RestoreView reads.
const MaxViewBytes = 1 << 20

// maxViewBodies is the most bodies a saved view may list.
const maxViewBodies = 1 << 12

// ErrView marks a saved view that is not valid: wrong format or version, a
// value out of range, or text that is not JSON of the saved shape.
var ErrView = fmt.Errorf("session: bad saved view")

// viewFile is the JSON shape of a saved view: the camera, how bodies are drawn,
// the section, and each body's visibility and colour. Bodies are matched by
// name on restore.
type viewFile struct {
	Format     string      `json:"format"`
	Version    int         `json:"version"`
	Camera     cameraFile  `json:"camera"`
	Display    string      `json:"display"`
	Background string      `json:"background"`
	PickMode   string      `json:"pickMode"`
	Section    sectionFile `json:"section"`
	// Explode is optional: a view without it leaves the exploded view as it is.
	Explode *explodeFile `json:"explode,omitempty"`
	Bodies  []bodyFile   `json:"bodies"`
}

type cameraFile struct {
	Projection   string    `json:"projection"`
	Eye          []float64 `json:"eye"`
	Target       []float64 `json:"target"`
	Up           []float64 `json:"up"`
	HalfHeightMM float64   `json:"halfHeightMM"`
	FovYDeg      float64   `json:"fovYDeg"`
}

// sectionFile is the section: on or off and the first plane. Planes are the
// further planes, if any.
type sectionFile struct {
	On      bool        `json:"on"`
	Axis    string      `json:"axis"`
	Offset  float64     `json:"offset"`
	Flip    bool        `json:"flip"`
	Animate bool        `json:"animate,omitempty"`
	Planes  []planeFile `json:"planes,omitempty"`
}

// planeFile is one further section plane.
type planeFile struct {
	Axis    string  `json:"axis"`
	Offset  float64 `json:"offset"`
	Flip    bool    `json:"flip"`
	Animate bool    `json:"animate,omitempty"`
}

type explodeFile struct {
	Factor float64 `json:"factor"`
	Axis   string  `json:"axis"`
}

type bodyFile struct {
	Name    string `json:"name"`
	Visible bool   `json:"visible"`
	Color   string `json:"color"`
}

func vec3(v r3.Vec) []float64 { return []float64{v.X, v.Y, v.Z} }

// SaveView returns the view as JSON: camera, display mode, background, pick
// mode, section, and the visibility and colour of each body. Offsets and
// camera values are written at full precision, so a restore reproduces them
// exactly.
func (s *Session) SaveView() ([]byte, error) {
	c := s.sc.Camera
	f := viewFile{
		Format: ViewFormat, Version: ViewVersion,
		Camera: cameraFile{
			Projection: "persp", Eye: vec3(c.Eye), Target: vec3(c.Target), Up: vec3(c.Up),
			HalfHeightMM: c.HalfHeight, FovYDeg: c.FovY * 180 / math.Pi,
		},
		Display: DisplayName(s.display), Background: HexColor(s.background), PickMode: s.mode.String(),
		Section: sectionFile{On: s.section.on, Axis: "", Offset: 0, Flip: false, Animate: false, Planes: nil},
		Explode: &explodeFile{Factor: s.explode.factor, Axis: s.explode.axisName()},
		Bodies:  make([]bodyFile, 0, len(s.bodies)),
	}
	if c.Projection == scene.Orthographic {
		f.Camera.Projection = "ortho"
	}
	for i, p := range s.section.planes {
		if i == 0 {
			f.Section.Axis, f.Section.Offset = axisNames[p.axis], finiteOrZero(p.offset)
			f.Section.Flip, f.Section.Animate = p.flip, p.animate
			continue
		}
		f.Section.Planes = append(f.Section.Planes, planeFile{
			Axis: axisNames[p.axis], Offset: finiteOrZero(p.offset), Flip: p.flip, Animate: p.animate,
		})
	}
	for _, b := range s.bodies {
		f.Bodies = append(f.Bodies, bodyFile{Name: b.Name, Visible: b.Visible, Color: HexColor(b.Color)})
	}
	return json.MarshalIndent(f, "", "  ")
}

// RestoreView applies a saved view. It checks everything before it changes
// anything, so an error leaves the session as it was. Bodies are matched by
// name: a saved body with no loaded body of that name is reported in the
// warnings and skipped, and a loaded body the file does not mention keeps its
// appearance. Warnings are not errors.
func (s *Session) RestoreView(data []byte) ([]string, error) {
	if len(data) > MaxViewBytes {
		return nil, fmt.Errorf("%w: %d bytes is over the %d byte limit", ErrView, len(data), MaxViewBytes)
	}
	var f viewFile
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrView, err)
	}
	if dec.More() {
		return nil, fmt.Errorf("%w: text after the view", ErrView)
	}
	plan, err := s.planRestore(f)
	if err != nil {
		return nil, err
	}
	// Everything is valid: apply.
	s.sc.SetCamera(plan.camera)
	s.display, s.background, s.mode = plan.display, plan.background, plan.mode
	s.section.on, s.section.planes, s.section.cur = f.Section.On, plan.planes, 0
	if plan.explode != nil {
		s.explode = *plan.explode
		s.place()
		s.sc.Bounds = s.allBounds()
	}
	s.section.bounds = s.restBounds()
	for i := range s.section.planes {
		p := &s.section.planes[i]
		lo, hi := s.section.span(p.axis)
		p.offset = max(lo, min(hi, p.offset))
		p.phase = s.section.phaseOf(*p)
	}
	for _, a := range plan.bodies {
		s.bodies[a.index].Visible, s.bodies[a.index].Color = a.visible, a.color
	}
	s.hasHover = false
	s.hoverDirty = s.hoverValid
	s.measure.clearPoints()
	return plan.warnings, nil
}

type bodyAssign struct {
	index   int
	visible bool
	color   [4]float32
}

type restorePlan struct {
	camera     scene.Camera
	display    drawlist.DisplayMode
	background [4]float32
	mode       PickMode
	planes     []sectionPlane
	explode    *explodeState
	bodies     []bodyAssign
	warnings   []string
}

// planRestore validates a saved view against the session and returns what to
// apply.
func (s *Session) planRestore(f viewFile) (restorePlan, error) {
	var p restorePlan
	bad := func(format string, args ...any) (restorePlan, error) {
		return restorePlan{}, fmt.Errorf("%w: %s", ErrView, fmt.Sprintf(format, args...))
	}
	if f.Format != ViewFormat {
		return bad("format is %q, want %q", f.Format, ViewFormat)
	}
	if f.Version != ViewVersion {
		return bad("version is %d, want %d", f.Version, ViewVersion)
	}
	cam := f.Camera
	switch cam.Projection {
	case "persp":
		p.camera.Projection = scene.Perspective
	case "ortho":
		p.camera.Projection = scene.Orthographic
	default:
		return bad("unknown projection %q", cam.Projection)
	}
	if len(cam.Eye) != 3 || len(cam.Target) != 3 || len(cam.Up) != 3 {
		return bad("the camera eye, target and up each need 3 numbers")
	}
	p.camera.Eye = r3.Vec{X: cam.Eye[0], Y: cam.Eye[1], Z: cam.Eye[2]}
	p.camera.Target = r3.Vec{X: cam.Target[0], Y: cam.Target[1], Z: cam.Target[2]}
	p.camera.Up = r3.Vec{X: cam.Up[0], Y: cam.Up[1], Z: cam.Up[2]}
	p.camera.HalfHeight, p.camera.FovY = cam.HalfHeightMM, cam.FovYDeg*math.Pi/180
	if !finiteAll(cam.Eye...) || !finiteAll(cam.Target...) || !finiteAll(cam.Up...) ||
		!finiteAll(cam.HalfHeightMM, cam.FovYDeg) {
		return bad("the camera has a value that is not finite")
	}
	if _, _, _, ok := p.camera.Basis(); !ok {
		return bad("the camera has no view direction")
	}
	if p.camera.Projection == scene.Orthographic && !(cam.HalfHeightMM > 0) {
		return bad("the orthographic half height %v is not positive", cam.HalfHeightMM)
	}
	if p.camera.Projection == scene.Perspective && !(cam.FovYDeg > 0 && cam.FovYDeg < 180) {
		return bad("the field of view %v is not between 0 and 180 degrees", cam.FovYDeg)
	}
	if d := p.camera.Distance(); !finiteAll(d) || d > 1e12 {
		return bad("the eye is %v mm from the target", d)
	}

	i := slices.Index(displayNames[:], f.Display)
	if i < 0 {
		return bad("unknown display mode %q", f.Display)
	}
	p.display = drawlist.DisplayMode(i)
	bg, err := ParseHexColor(f.Background)
	if err != nil {
		return bad("background: %s", err)
	}
	p.background = bg
	mode, ok := pickModeNames[f.PickMode]
	if !ok {
		return bad("unknown pick mode %q", f.PickMode)
	}
	p.mode = mode
	if len(f.Section.Planes)+1 > drawlist.MaxSections {
		return bad("%d section planes is over the %d limit", len(f.Section.Planes)+1, drawlist.MaxSections)
	}
	specs := append([]planeFile{{
		Axis: f.Section.Axis, Offset: f.Section.Offset, Flip: f.Section.Flip, Animate: f.Section.Animate,
	}}, f.Section.Planes...)
	for _, sp := range specs {
		axis := slices.Index(axisNames[:], sp.Axis)
		if axis < 0 {
			return bad("unknown section axis %q", sp.Axis)
		}
		if !finiteAll(sp.Offset) {
			return bad("the section offset is not finite")
		}
		p.planes = append(p.planes, sectionPlane{axis: axis, offset: sp.Offset, flip: sp.Flip, animate: sp.Animate, phase: 0})
	}
	if f.Explode != nil {
		a := slices.Index(explodeAxisNames[:], f.Explode.Axis)
		if a < 0 {
			return bad("unknown explode axis %q", f.Explode.Axis)
		}
		if !finiteAll(f.Explode.Factor) || f.Explode.Factor < 0 || f.Explode.Factor > scene.MaxExplodeFactor {
			return bad("the explode factor %v is not between 0 and %v", f.Explode.Factor, scene.MaxExplodeFactor)
		}
		p.explode = &explodeState{factor: f.Explode.Factor, axis: a - 1}
	}
	if len(f.Bodies) > maxViewBodies {
		return bad("%d bodies is over the %d limit", len(f.Bodies), maxViewBodies)
	}

	taken := make([]bool, len(s.bodies))
	for _, sb := range f.Bodies {
		color, err := ParseHexColor(sb.Color)
		if err != nil {
			return bad("body %q: %s", sb.Name, err)
		}
		idx := -1
		for j, b := range s.bodies {
			if b.Name == sb.Name && !taken[j] {
				idx = j
				break
			}
		}
		if idx < 0 {
			p.warnings = append(p.warnings, fmt.Sprintf("no loaded body named %q", sb.Name))
			continue
		}
		taken[idx] = true
		p.bodies = append(p.bodies, bodyAssign{index: idx, visible: sb.Visible, color: color})
	}
	return p, nil
}

func finiteAll(vs ...float64) bool {
	for _, v := range vs {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}
