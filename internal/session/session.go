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

	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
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
}

// Session holds what the viewer shows and the state input changes.
type Session struct {
	vp      scene.Viewport
	sc      scene.Scene
	bodies  []Body
	builder *drawlist.Builder
	index   *pick.Index
	in      inputState

	mode      PickMode
	selection []Selection
	last      LastPick
	hasLast   bool

	hover                  Selection
	hasHover               bool
	hoverX, hoverY         float64
	hoverValid, hoverDirty bool
	overlays               map[overlayKey]*drawlist.Overlay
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
	s.index = pick.NewIndex(nil)
	s.in = newInputState()
	s.overlays = map[overlayKey]*drawlist.Overlay{}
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

// ErrNoBodies is returned by Load for an empty body list.
var ErrNoBodies = errors.New("session: no bodies to load")

// Load prepares every body and, only when all succeed, replaces the shown
// scene and fits the camera to it, keeping the projection. A failure leaves
// the previous scene and camera untouched. names labels the bodies; a missing
// name is "body N".
func (s *Session) Load(ctx context.Context, bodies []load.Body, names []string) error {
	if len(bodies) == 0 {
		return ErrNoBodies
	}
	prepared := make([]Body, 0, len(bodies))
	var bounds scene.Bounds
	for i, b := range bodies {
		mesh, err := meshprep.Prepare(ctx, b.Mesh, meshprep.DefaultOptions())
		if err != nil {
			return err
		}
		name := fmt.Sprintf("body %d", i+1)
		if i < len(names) && names[i] != "" {
			name = names[i]
		}
		prepared = append(prepared, Body{
			Name: name, Mesh: mesh, Sheet: b.Sheet, Magic: b.Magic, ChordMM: b.ChordMM, SenderBound: b.SenderBound,
		})
		box := scene.Bounds{Min: mesh.Min, Max: mesh.Max}
		if i == 0 {
			bounds = box
		} else {
			bounds = bounds.Union(box)
		}
	}
	s.bodies = prepared
	s.selection, s.hasHover, s.hasLast = nil, false, false
	s.rebuild()
	s.sc = scene.Fit(bounds, s.vp.Aspect(), s.sc.Camera.Projection)
	return nil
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
	s.index = pick.NewIndex(meshes)
	s.overlays = map[overlayKey]*drawlist.Overlay{}
}

// Frame returns the draw list for the current state and viewport.
func (s *Session) Frame() drawlist.DrawList {
	s.resolveHover()
	return s.builder.Build(s.sc.Camera, s.vp, s.overlayList()...)
}
