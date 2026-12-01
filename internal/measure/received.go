package measure

import (
	"context"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad/bodywire"
	"github.com/lestrrat-3d/units"
)

// ReceivedFaceArea returns the area in mm² decad states for a received face,
// with decad's bound. It is the closed form of the received surface for an
// analytic face and the sum of the facets for a faceted one, so it does not
// depend on the tessellation chord. A face decad does not measure is decad's
// error, such as decad.ErrUnsupported.
func ReceivedFaceArea(ctx context.Context, f *bodywire.Face) (Quantity, error) {
	m, err := f.Area(ctx)
	if err != nil {
		return Quantity{}, err
	}
	return quantity(m, units.SquareMillimeters(1))
}

// ReceivedEdgeLength returns the length in mm decad states for a received edge,
// with decad's bound, under the rules of ReceivedFaceArea.
func ReceivedEdgeLength(ctx context.Context, e *bodywire.Edge) (Quantity, error) {
	m, err := e.Length(ctx)
	if err != nil {
		return Quantity{}, err
	}
	return quantity(m, units.Millimeters(1))
}

// SurfaceName returns the name of a surface kind as the page shows it.
func SurfaceName(k decad.SurfaceKind) string {
	switch k {
	case decad.KindPlane:
		return "plane"
	case decad.KindCylinder:
		return "cylinder"
	case decad.KindCone:
		return "cone"
	case decad.KindSphere:
		return "sphere"
	case decad.KindTorus:
		return "torus"
	case decad.KindNURBS:
		return "nurbs"
	case decad.KindFaceted:
		return "faceted"
	}
	return "unknown"
}
