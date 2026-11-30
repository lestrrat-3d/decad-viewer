package measure

import (
	"context"
	"errors"
	"fmt"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/r3"
	"github.com/lestrrat-3d/units"
)

// Section is the cut of a closed mesh by a plane perpendicular to a world
// axis, read by decad's exact mesh section.
type Section struct {
	// Area and Perimeter are decad's readings of the mesh's cut in mm² and mm,
	// each with decad's bound. Area counts holes negative; Perimeter is the
	// length of every loop, holes included.
	Area, Perimeter Quantity
	// Loops is the number of closed loops of the cut.
	Loops int
	// Regions is the number of outer loops and Holes the number of holes in
	// them. RegionsErr is set, and both are zero, when decad cannot group the
	// loops, which happens when loops touch: move the plane off the vertex.
	Regions, Holes int
	RegionsErr     error
	// Segments are the outlines of the regions as world-space line segments in
	// mm, or of the raw loops when RegionsErr is set. They are empty when the
	// plane misses the mesh.
	Segments [][2]r3.Vec
}

// PlaneFrame returns the frame of the plane perpendicular to the world axis (0
// for x, 1 for y, 2 for z) at offset mm along it. Its normal is +axis, and U
// and V run along the next two axes, so the frame is right-handed. It returns
// an error for an axis outside 0 to 2 or an offset that is not finite.
func PlaneFrame(axis int, offset float64) (r3.Frame, error) {
	if axis < 0 || axis > 2 {
		return r3.Frame{}, fmt.Errorf("measure: axis %d is not 0, 1 or 2", axis)
	}
	unit := func(a int) r3.Vec {
		var v [3]float64
		v[a] = 1
		return r3.Vec{X: v[0], Y: v[1], Z: v[2]}
	}
	var origin [3]float64
	origin[axis] = offset
	return r3.NewFrame(r3.Vec{X: origin[0], Y: origin[1], Z: origin[2]}, unit((axis+1)%3), unit((axis+2)%3))
}

// CutSection cuts the closed mesh with the plane perpendicular to axis at
// offset and reads decad's area and perimeter of the cut with their bounds. The
// mesh must be closed and wound outward, else the error is decad.ErrNotSolid.
// A vertex exactly on the plane counts as on its +axis side (decad's rule), so
// a plane that lies in a face reads the cut just below it. The context is
// passed to decad, which stops when it is cancelled.
func CutSection(ctx context.Context, m *decad.MeshBody, axis int, offset float64) (Section, error) {
	var out Section
	frame, err := PlaneFrame(axis, offset)
	if err != nil {
		return out, err
	}
	sec, err := m.Section(ctx, frame)
	if err != nil {
		return out, err
	}
	if out.Area, err = quantity(sec.Area, units.SquareMillimeters(1)); err != nil {
		return out, err
	}
	if out.Perimeter, err = quantity(sec.Perimeter, units.Millimeters(1)); err != nil {
		return out, err
	}
	out.Loops = len(sec.Outline.Loops)
	regions, err := sec.Outline.Regions(ctx)
	switch {
	case err == nil:
		for _, r := range regions {
			out.Regions++
			out.Holes += len(r.Holes)
			out.Segments = appendLoop(out.Segments, r.Outer)
			for _, h := range r.Holes {
				out.Segments = appendLoop(out.Segments, h)
			}
		}
	case errors.Is(err, decad.ErrUnsupported):
		out.RegionsErr = err
		for _, l := range sec.Outline.Loops {
			out.Segments = appendLoop(out.Segments, l)
		}
	default:
		return out, err
	}
	return out, nil
}

// appendLoop adds the segments of a closed loop, including the one from the last
// point back to the first when the loop does not repeat it. A zero-length
// segment is skipped.
func appendLoop(segs [][2]r3.Vec, loop []r3.Vec) [][2]r3.Vec {
	for i, a := range loop {
		b := loop[(i+1)%len(loop)]
		if a != b {
			segs = append(segs, [2]r3.Vec{a, b})
		}
	}
	return segs
}
