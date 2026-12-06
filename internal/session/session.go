// Package session is the viewer's application state: the loaded bodies, the
// scene and camera, and the input and command handling that change them. It
// sits between the layers L1 to L4, which it calls, and the browser program,
// which only forwards DOM events to it and draws what it returns. It imports
// no syscall/js, so every behaviour is testable natively. A Session is not
// safe for concurrent use; its owner serialises calls.
package session

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/measure"
	"github.com/lestrrat-3d/decad-viewer/internal/meshprep"
	"github.com/lestrrat-3d/decad-viewer/internal/pick"
	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/r3"
)

// Body is one loaded body.
type Body struct {
	// Name is the label shown for the body.
	Name string
	// Mesh is the prepared mesh.
	Mesh *meshprep.Mesh
	// Sheet reports an open sheet.
	Sheet bool
	// Magic, ChordMM and SenderBound are copied from the decoded body.
	Magic       string
	ChordMM     float64
	SenderBound load.SenderBound
	// Source is the decoded mesh body decad measures.
	Source *decad.MeshBody
	// props caches the measurement of Source, read on first use.
	props *measure.Body
	// mass caches the last mass properties read, by density.
	mass *massReading
	// Identity is decad's face and edge identity of the body, nil when decad
	// states none and faces and edges come from the crease angle.
	Identity *load.Identity
	// received caches decad's readings of Identity's faces and edges.
	received *receivedReadings
	// Color is the base colour of the body's surfaces and Visible is false when
	// the body is hidden. A hidden body is neither drawn nor picked.
	Color   [4]float32
	Visible bool
}

// palette holds the colours new bodies take in turn. The first is the viewer's
// solid colour, so a lone body keeps it.
var palette = [...][4]float32{
	drawlist.SolidColor,
	{0.875, 0.625, 0.5, 1},
	{0.625, 0.875, 0.625, 1},
	{0.875, 0.875, 0.5, 1},
	{0.75, 0.625, 0.875, 1},
	{0.5, 0.875, 0.875, 1},
}

// Session holds what the viewer shows and the state input changes.
type Session struct {
	vp      scene.Viewport
	sc      scene.Scene
	bodies  []Body
	builder *drawlist.Builder
	// baseIndex is the BVH of the meshes where they are placed; index is the
	// same BVH displaced by offsets.
	baseIndex *pick.Index
	index     *pick.Index
	in        inputState
	// explode is the exploded view and offsets the displacement it gives each
	// body, in world mm. offsets is nil when nothing is displaced.
	explode explodeState
	offsets []r3.Vec

	display    drawlist.DisplayMode
	background [4]float32
	section    sectionState
	// cuts caches the exact section of each body by each plane offset read.
	cuts    sectionCache
	measure measureState
	// clearance caches decad's clearance of body pairs and the overlay of the pair drawn.
	clearance clearanceState

	mode      PickMode
	selection []Selection
	last      LastPick
	hasLast   bool

	hover                  Selection
	hasHover               bool
	hoverX, hoverY         float64
	hoverValid, hoverDirty bool
	hoverPoint             r3.Vec
	hoverHasPoint          bool
	hoverCamera            scene.Camera
	overlays               map[overlayKey]*drawlist.Overlay
	history                *history
}

// defaultViewport is the size a session assumes until SetViewport.
var defaultViewport = scene.Viewport{Width: 800, Height: 600}

// unitBounds is the box shown when nothing is loaded.
func unitBounds() scene.Bounds {
	return scene.Bounds{Min: r3.Vec{X: -0.5, Y: -0.5, Z: -0.5}, Max: r3.Vec{X: 0.5, Y: 0.5, Z: 0.5}}
}

// New returns an empty session that shows nothing.
func New() *Session {
	s := new(Session)
	s.vp = defaultViewport
	s.sc = scene.Fit(unitBounds(), s.vp.Aspect(), scene.Perspective)
	s.builder = drawlist.NewBuilder(nil)
	s.baseIndex = pick.NewIndex(nil)
	s.index = s.baseIndex
	s.explode = explodeState{factor: 0, axis: explodeRadial}
	s.in = newInputState()
	s.measure = measureState{tool: MeasureOff, points: nil, density: 1, overlay: nil}
	s.section = newSectionState()
	s.display = drawlist.DisplayShadedEdges
	s.background = drawlist.ClearColor
	s.overlays = map[overlayKey]*drawlist.Overlay{}
	s.history = newHistory()
	s.trackBuiltins()
	return s
}

// SetViewport sets the framebuffer size in pixels. A size under 1 px on a side
// or not finite is ignored.
func (s *Session) SetViewport(vp scene.Viewport) {
	if !(vp.Width >= 1) || !(vp.Height >= 1) || vp.Width > 1<<20 || vp.Height > 1<<20 {
		return
	}
	s.vp = vp
}

// Viewport returns the framebuffer size.
func (s *Session) Viewport() scene.Viewport { return s.vp }

// Camera returns the current camera.
func (s *Session) Camera() scene.Camera { return s.sc.Camera }

// SetCamera replaces the camera; the clip distances follow the loaded bounds.
func (s *Session) SetCamera(c scene.Camera) { s.sc.SetCamera(c) }

// Bounds returns the bounds of everything loaded, or the unit box when empty.
func (s *Session) Bounds() scene.Bounds { return s.sc.Bounds }

// NumBodies returns the number of loaded bodies.
func (s *Session) NumBodies() int { return len(s.bodies) }

// Bodies returns the loaded bodies. The slice is the session's; callers must
// not change it.
func (s *Session) Bodies() []Body { return s.bodies }

// Clear drops the scene and its history while keeping display preferences.
func (s *Session) Clear() {
	projection := s.sc.Camera.Projection
	viewport, display, background, density, mode := s.vp, s.display, s.background, s.measure.density, s.mode
	*s = *New()
	s.vp, s.display, s.background, s.measure.density, s.mode = viewport, display, background, density, mode
	s.sc = scene.Fit(unitBounds(), viewport.Aspect(), projection)
}

// ErrNoBodies is returned by Load for an empty body list.
var ErrNoBodies = errors.New("session: no bodies to load")

// Load replaces the shown scene with the bodies and fits the camera to it,
// keeping the projection. See Add for the rules.
func (s *Session) Load(ctx context.Context, bodies []load.Body, names []string) error {
	return s.add(ctx, bodies, names, false, nil)
}

// Add appends the bodies to the shown scene and fits the camera to the whole.
// Every body is prepared first and the scene changes only when all succeed; a
// failure leaves the previous scene and camera untouched. A body that carries
// its own name (a part of a STEP assembly) keeps it; otherwise names labels the
// body and a missing name is "body N". A body takes the colour it carries, or
// else the next palette colour, and is visible.
func (s *Session) Add(ctx context.Context, bodies []load.Body, names []string) error {
	return s.add(ctx, bodies, names, true, nil)
}

// AddAndDraw appends bodies only if drawing the staged session succeeds.
func (s *Session) AddAndDraw(ctx context.Context, bodies []load.Body, names []string, draw func(*Session) error) error {
	return s.add(ctx, bodies, names, true, draw)
}

func (s *Session) add(ctx context.Context, bodies []load.Body, names []string, keep bool, draw func(*Session) error) error {
	if len(bodies) == 0 {
		return ErrNoBodies
	}
	var all []Body
	var usedNames map[string]struct{}
	if keep {
		all = slices.Clone(s.bodies)
		usedNames = make(map[string]struct{}, len(all)+len(bodies))
		for _, body := range all {
			usedNames[body.Name] = struct{}{}
		}
	}
	base := len(all)
	for i, b := range bodies {
		mesh, err := meshprep.PrepareIdentity(ctx, b.Mesh, b.Identity, meshprep.DefaultOptions())
		if err != nil {
			return err
		}
		name := fmt.Sprintf("body %d", base+i+1)
		switch {
		case b.Name != "":
			name = b.Name
		case i < len(names) && names[i] != "":
			name = names[i]
		}
		if keep {
			baseName := name
			for suffix := 2; ; suffix++ {
				if _, taken := usedNames[name]; !taken {
					break
				}
				name = fmt.Sprintf("%s #%d", baseName, suffix)
			}
			usedNames[name] = struct{}{}
		}
		col := palette[(base+i)%len(palette)]
		if b.Color != nil {
			col = [4]float32{float32(b.Color.R) / 255, float32(b.Color.G) / 255, float32(b.Color.B) / 255, 1}
		}
		all = append(all, Body{
			Name: name, Mesh: mesh, Source: b.Mesh, props: nil, mass: nil, Identity: b.Identity, received: newReceivedReadings(), Sheet: b.Sheet, Magic: b.Magic, ChordMM: b.ChordMM, SenderBound: b.SenderBound,
			Color: col, Visible: true,
		})
	}
	next := *s
	next.bodies = all
	if !keep {
		next.selection = nil
	}
	if draw != nil {
		// Staging the frame can adjust planes and populate caches.
		next.section.planes = slices.Clone(s.section.planes)
		next.clearance.readings = maps.Clone(s.clearance.readings)
		next.cuts.entries = maps.Clone(s.cuts.entries)
		next.cuts.order = slices.Clone(s.cuts.order)
		for key, entry := range next.cuts.entries {
			entryCopy := *entry
			next.cuts.entries[key] = &entryCopy
		}
	}
	next.hasHover, next.hasLast = false, false
	next.measure.clearPoints()
	next.rebuild()
	next.sc = scene.Fit(next.allBounds(), next.vp.Aspect(), next.sc.Camera.Projection)
	next.section.fit(next.restBounds())
	if draw != nil {
		if err := draw(&next); err != nil {
			return err
		}
	}
	*s = next
	s.ClearHistory()
	return nil
}

// allBounds returns the union of the bodies' bounds where they are shown,
// including any explode offset.
func (s *Session) allBounds() scene.Bounds {
	var out scene.Bounds
	for i, b := range s.bodies {
		box := scene.Bounds{Min: b.Mesh.Min, Max: b.Mesh.Max}.Shift(s.offset(i))
		if i == 0 {
			out = box
		} else {
			out = out.Union(box)
		}
	}
	return out
}

// rebuild lays out the draw buffers for the current bodies.
func (s *Session) rebuild() {
	items := make([]drawlist.Item, len(s.bodies))
	for i, b := range s.bodies {
		items[i] = drawlist.Item{Mesh: b.Mesh, Sheet: b.Sheet}
	}
	s.builder = drawlist.NewBuilder(items)
	meshes := make([]*meshprep.Mesh, len(s.bodies))
	for i, b := range s.bodies {
		meshes[i] = b.Mesh
	}
	s.baseIndex = pick.NewIndex(meshes)
	s.place()
	s.overlays = map[overlayKey]*drawlist.Overlay{}
}

// style returns the draw style of the current appearance.
func (s *Session) style() drawlist.Style {
	st := drawlist.Style{
		Display: s.display, Background: s.background, Items: make([]drawlist.ItemStyle, len(s.bodies)), Section: nil, ExtraSections: nil,
		Offsets: s.offsets,
	}
	if s.sectionActive() {
		planes, _ := s.section.sections()
		st.Section = &planes[0]
		st.ExtraSections = planes[1:]
	}
	for i, b := range s.bodies {
		st.Items[i] = drawlist.ItemStyle{Color: b.Color, Visible: b.Visible}
	}
	return st
}

// Frame returns the draw list for the current state and viewport.
func (s *Session) Frame() drawlist.DrawList {
	s.resolveHover()
	overlays := s.overlayList()
	if o := s.measureOverlay(); o != nil {
		overlays = append(overlays, o)
	}
	if o := s.clearanceOverlay(); o != nil {
		overlays = append(overlays, o)
	}
	overlays = append(overlays, s.sectionOverlays()...)
	return s.builder.BuildStyled(s.sc.Camera, s.vp, s.style(), overlays...)
}

// massReading is one cached reading of a body's mass properties.
type massReading struct {
	density float64
	value   measure.Mass
	err     error
}
