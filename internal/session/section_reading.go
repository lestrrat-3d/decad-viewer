package session

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/measure"
)

// SyncTriangles is the most triangles a body may have for its section to be
// read inside State and Frame. decad's exact slicer takes about 80 ms per million
// triangles natively, so a body this size costs a few milliseconds and the
// outline can follow a dragged or animated plane. A larger body is read by
// SettleSection, once the plane has stopped.
const SyncTriangles = 50_000

// maxSectionCache is the most cut readings kept. A plane that moves leaves one
// entry per offset it visited; the oldest go first.
const maxSectionCache = 96

// sectionKey names one cut: the mesh, the axis and the exact offset. The side
// the plane keeps is not part of it, since both sides share the cut.
type sectionKey struct {
	mesh   *decad.MeshBody
	axis   int
	offset uint64
}

// sectionEntry is a cached cut, or the reason there is none.
type sectionEntry struct {
	cut     measure.Section
	err     error
	overlay *drawlist.Overlay
}

// sectionCache holds cuts by key, oldest first in order.
type sectionCache struct {
	entries map[sectionKey]*sectionEntry
	order   []sectionKey
}

func (c *sectionCache) put(k sectionKey, e *sectionEntry) {
	if c.entries == nil {
		c.entries = map[sectionKey]*sectionEntry{}
	}
	if _, ok := c.entries[k]; !ok {
		c.order = append(c.order, k)
	}
	c.entries[k] = e
	for len(c.order) > maxSectionCache {
		delete(c.entries, c.order[0])
		c.order = c.order[1:]
	}
}

// sectionJob is one cut a reading needs: plane index and body index.
type sectionJob struct {
	plane, body int
	key         sectionKey
}

// sectionJobs lists the cuts of every plane on every visible solid body. It is
// empty while the section is off or the view is exploded.
func (s *Session) sectionJobs() []sectionJob {
	if !s.sectionActive() {
		return nil
	}
	var out []sectionJob
	for pi, p := range s.section.planes {
		if math.IsNaN(p.offset) || math.IsInf(p.offset, 0) {
			continue
		}
		for bi, b := range s.bodies {
			if !b.Visible || b.Sheet {
				continue
			}
			out = append(out, sectionJob{
				plane: pi, body: bi, key: sectionKey{mesh: b.Source, axis: p.axis, offset: math.Float64bits(p.offset + 0)},
			})
		}
	}
	return out
}

// cut reads a job's section unless it is cached. A cancelled context caches
// nothing.
func (s *Session) cut(ctx context.Context, j sectionJob) (*sectionEntry, error) {
	if e, ok := s.cuts.entries[j.key]; ok {
		return e, nil
	}
	sec, err := measure.CutSection(ctx, j.key.mesh, j.key.axis, math.Float64frombits(j.key.offset))
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	e := &sectionEntry{cut: sec, err: err, overlay: nil}
	s.cuts.put(j.key, e)
	return e, nil
}

// readSection returns the cached cut of j, or reads it now when the body is
// small enough to do so inside a frame. It returns nil for a cut that waits for
// SettleSection.
func (s *Session) readSection(j sectionJob) *sectionEntry {
	if e, ok := s.cuts.entries[j.key]; ok {
		return e
	}
	if len(s.bodies[j.body].Mesh.Indices)/3 > SyncTriangles {
		return nil
	}
	e, _ := s.cut(context.Background(), j)
	return e
}

// SettleSection reads every section cut that State and Frame left waiting
// because its body is over SyncTriangles. It does nothing while a plane
// animates, so the page calls it once the plane rests. It stops at the first
// cut whose context ends and returns the context's error; cuts already read stay
// cached. It reports whether it read any.
func (s *Session) SettleSection(ctx context.Context) (bool, error) {
	if s.Animating() {
		return false, nil
	}
	read := false
	for _, j := range s.sectionJobs() {
		if _, ok := s.cuts.entries[j.key]; ok {
			continue
		}
		if _, err := s.cut(ctx, j); err != nil {
			return read, err
		}
		read = true
	}
	return read, nil
}

// SectionPending reports whether a section cut waits for SettleSection.
func (s *Session) SectionPending() bool {
	if s.Animating() {
		return false
	}
	for _, j := range s.sectionJobs() {
		if _, ok := s.cuts.entries[j.key]; !ok && len(s.bodies[j.body].Mesh.Indices)/3 > SyncTriangles {
			return true
		}
	}
	return false
}

// sectionOverlays returns the outline overlays of the cuts that are read, built
// once per cut.
func (s *Session) sectionOverlays() []*drawlist.Overlay {
	var out []*drawlist.Overlay
	for _, j := range s.sectionJobs() {
		e := s.readSection(j)
		if e == nil || e.err != nil {
			continue
		}
		if e.overlay == nil && len(e.cut.Segments) > 0 {
			n := axisVec(j.key.axis)
			e.overlay = drawlist.NewOutlineOverlay(e.cut.Segments, drawlist.Section{
				Normal: n, D: math.Float64frombits(j.key.offset),
			})
		}
		if e.overlay != nil {
			out = append(out, e.overlay)
		}
	}
	return out
}

// SectionReading is the cut of one visible solid body by one section plane in
// State. Status is "ready" (Rows hold the readings), "pending" (the body is
// large and SettleSection has not read it), "unavailable" (the mesh is not a
// closed solid) or "error" (Note says why).
type SectionReading struct {
	Plane int    `json:"plane"`
	Label string `json:"label"`
	Body  int    `json:"body"`
	Name  string `json:"name"`
	// Status is one of ready, pending, unavailable and error.
	Status string `json:"status"`
	Note   string `json:"note"`
	// Rows are the area and perimeter with decad's bounds.
	Rows []Row `json:"rows"`
	// Loops, Regions and Holes describe the cut; all are 0 when the plane misses
	// the body.
	Loops   int `json:"loops"`
	Regions int `json:"regions"`
	Holes   int `json:"holes"`
}

// srcDecad is the source of a reading decad makes of the mesh.
const srcDecad = "decad"

const sectionNote = "exact section of the mesh (decad), with decad's bound; the source solid differs by the tessellation"

// sectionReadings returns a reading per plane and visible solid body.
func (s *Session) sectionReadings() []SectionReading {
	jobs := s.sectionJobs()
	out := make([]SectionReading, 0, len(jobs))
	for _, j := range jobs {
		p := s.section.planes[j.plane]
		r := SectionReading{
			Plane: j.plane, Label: planeLabel(j.plane, p), Body: j.body, Name: s.label(Selection{Kind: KindBody, Body: j.body, Index: 0}),
			Status: "", Note: "", Rows: []Row{}, Loops: 0, Regions: 0, Holes: 0,
		}
		e := s.readSection(j)
		switch {
		case e == nil:
			r.Status, r.Note = "pending", "reading the section of a large body"
		case errors.Is(e.err, decad.ErrNotSolid):
			r.Status, r.Note = "unavailable", "not a closed, outward-wound solid"
		case e.err != nil:
			r.Status, r.Note = "error", e.err.Error()
		default:
			note := sectionNote
			if load.IsDisplayMesh(s.bodies[j.body].Magic) {
				note = "section of the display mesh (decad), with decad's bound"
			}
			r.Status, r.Note = "ready", note
			r.Loops, r.Regions, r.Holes = e.cut.Loops, e.cut.Regions, e.cut.Holes
			r.Rows = []Row{
				{Name: "section area", Value: e.cut.Area.Value, Unit: "mm²", Bound: e.cut.Area.Bound, Source: srcDecad, Note: note},
				{Name: "section perimeter", Value: e.cut.Perimeter.Value, Unit: "mm", Bound: e.cut.Perimeter.Bound, Source: srcDecad, Note: note},
			}
			if e.cut.RegionsErr != nil {
				r.Note = "loops touch at a vertex, so regions are not counted; move the plane off it"
			}
		}
		out = append(out, r)
	}
	return out
}

// planeLabel names plane i for the page.
func planeLabel(i int, p sectionPlane) string {
	return fmt.Sprintf("%d: %s = %s", i+1, axisNames[p.axis], formatOffset(p.offset))
}

func formatOffset(v float64) string { return fmt.Sprintf("%.7g mm", v) }
