package scene

import (
	"math"

	"github.com/lestrrat-3d/r3"
)

// MaxExplodeFactor is the largest explode factor ExplodeOffsets accepts.
const MaxExplodeFactor = 4

// ExplodeOffsets returns the displacement of each body in an exploded view. A
// body whose bounds centre is c moves by factor * (c - C), where C is the centre
// of the union of all the bounds. With axis set (a unit vector) only the
// component of c - C along the axis counts: the body moves by
// factor * dot(c - C, axis) * axis, so bodies spread along that line. A body at
// the scene centre does not move. Factor is clamped to [0, MaxExplodeFactor]; a
// factor that is not finite, a non-finite centre or a zero axis gives a zero
// offset. Bodies are not moved relative to their own geometry, so no mesh data
// changes: the offset is added to the body's placement only.
func ExplodeOffsets(centres []r3.Vec, sceneCentre r3.Vec, factor float64, axis *r3.Vec) []r3.Vec {
	out := make([]r3.Vec, len(centres))
	if math.IsNaN(factor) || math.IsInf(factor, 0) {
		return out
	}
	factor = max(0, min(MaxExplodeFactor, factor))
	var dir r3.Vec
	if axis != nil {
		u, ok := axis.Normalize()
		if !ok {
			return out
		}
		dir = u
	}
	for i, c := range centres {
		d := c.Sub(sceneCentre)
		if axis != nil {
			d = dir.Scale(d.Dot(dir))
		}
		o := d.Scale(factor)
		if math.IsNaN(o.X+o.Y+o.Z) || math.IsInf(o.X+o.Y+o.Z, 0) {
			continue
		}
		out[i] = o
	}
	return out
}

// Shift returns the bounds moved by d.
func (b Bounds) Shift(d r3.Vec) Bounds { return Bounds{Min: b.Min.Add(d), Max: b.Max.Add(d)} }
