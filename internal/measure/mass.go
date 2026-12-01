package measure

import (
	"context"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/units"
)

// Mass is the mass, centre and inertia of a closed mesh at a uniform density,
// as decad reads them, each with decad's bound.
type Mass struct {
	// Mass is in grams.
	Mass Quantity
	// Center is the centre of mass in mm.
	Center [3]Quantity
	// Inertia is the tensor about the centre of mass in g·mm², in world
	// axes. Mixed entries include the physical minus sign.
	Inertia InertiaTensor
}

// InertiaTensor is a symmetric inertia tensor, each entry with decad's bound.
type InertiaTensor struct {
	XX, YY, ZZ, XY, XZ, YZ Quantity
}

// MassProperties reads the mass, centre and inertia of the closed mesh m at a
// density in g/cm³ with decad's MeshBody.MassProperties. A mesh that is not a
// closed, outward-wound solid is decad.ErrNotSolid, a density that is not
// positive and finite is decad's error for it, and a cancelled ctx is its error.
func MassProperties(ctx context.Context, m *decad.MeshBody, densityGPerCM3 float64) (Mass, error) {
	props, err := m.MassProperties(ctx, units.GramsPerCubicCentimeter(densityGPerCM3))
	if err != nil {
		return Mass{}, err
	}
	var out Mass
	if out.Mass, err = quantity(props.Mass, units.Grams(1)); err != nil {
		return Mass{}, err
	}
	bound, err := props.Center.Bound.In(units.Millimeters(1).Unit())
	if err != nil {
		return Mass{}, err
	}
	c := props.Center.Value
	for i, v := range [3]float64{c.X, c.Y, c.Z} {
		out.Center[i] = Quantity{Value: v, Bound: bound}
	}
	// decad states inertia in kg·mm²; the page shows g·mm².
	kg2g := func(m decad.Measurement) (Quantity, error) {
		q, err := quantity(m, units.KilogramSquareMillimeters(1))
		return Quantity{Value: q.Value * 1000, Bound: q.Bound * 1000}, err
	}
	for _, f := range []struct {
		dst *Quantity
		src decad.Measurement
	}{
		{&out.Inertia.XX, props.Inertia.XX}, {&out.Inertia.YY, props.Inertia.YY}, {&out.Inertia.ZZ, props.Inertia.ZZ},
		{&out.Inertia.XY, props.Inertia.XY}, {&out.Inertia.XZ, props.Inertia.XZ}, {&out.Inertia.YZ, props.Inertia.YZ},
	} {
		if *f.dst, err = kg2g(f.src); err != nil {
			return Mass{}, err
		}
	}
	return out, nil
}

// MassGrams returns the mass in grams of volumeMM3 at a density in g/cm³. It is
// the mass of decad's volume, for a mesh whose moments decad cannot read.
func MassGrams(volumeMM3, densityGPerCM3 float64) float64 {
	return volumeMM3 / 1000 * densityGPerCM3
}
