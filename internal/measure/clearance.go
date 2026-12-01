package measure

import (
	"context"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/r3"
	"github.com/lestrrat-3d/units"
)

// Clearance is the least distance between the regions of two closed meshes and
// the two points that attain it.
type Clearance struct {
	// Distance is in mm with decad's bound: the rounding of one square root. It
	// is zero when the regions share a point.
	Distance Quantity
	// A is the point of the first mesh and B the point of the second, in mm.
	// They are one point when Distance is zero.
	A, B r3.Vec
	// OffSurface is in mm how far A or B can lie from its exact point; it is
	// the rounding of the coordinates and is zero when both are exact.
	OffSurface float64
}

// BodyClearance reads decad's MeshBody.Clearance of a and b. A mesh that is
// not closed is decad.ErrNotSolid, work past decad's ceiling is
// decad.ErrUnsupported, and a cancelled ctx is its error.
func BodyClearance(ctx context.Context, a, b *decad.MeshBody) (Clearance, error) {
	c, err := a.Clearance(ctx, b)
	if err != nil {
		return Clearance{}, err
	}
	d, err := quantity(c.Distance, units.Millimeters(1))
	if err != nil {
		return Clearance{}, err
	}
	off, err := c.OffSurface.In(units.Millimeters(1).Unit())
	if err != nil {
		return Clearance{}, err
	}
	return Clearance{Distance: d, A: c.A, B: c.B, OffSurface: off}, nil
}
