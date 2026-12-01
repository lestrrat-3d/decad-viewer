package fixture_test

import (
	"bytes"
	"math"
	"testing"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/fixture"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/r3"
	"github.com/lestrrat-3d/units"
	"github.com/stretchr/testify/require"
)

// mmLength reads a length quantity in mm.
func mmLength(t testing.TB, v units.Value) float64 {
	t.Helper()
	f, err := v.In(units.Millimeters(1).Unit())
	require.NoError(t, err)
	return f
}

// requireVolume fails unless the source body's volume equals want within
// decad's own bound plus the rounding of evaluating want in float64 (4 ops
// cover pi times a product of three dimensions).
func requireVolume(t *testing.T, body *decad.Body, want float64) {
	t.Helper()
	vol, err := body.Volume()
	require.NoError(t, err)
	require.InDelta(t, want, mmCubed(t, vol.Value), volumeTol(t, vol, want))
}

// volumeTol is decad's bound on the volume plus the float64 rounding of want.
func volumeTol(t testing.TB, vol decad.Measurement, want float64) float64 {
	t.Helper()
	return mmCubed(t, vol.Bound) + vtest.Bound(want, 4)
}

// boxTol is decad's Box bound plus slack.
func boxTol(t testing.TB, b decad.Box, slack float64) float64 {
	t.Helper()
	return mmLength(t, b.Bound) + slack
}

func mmCubed(t testing.TB, v units.Value) float64 {
	t.Helper()
	f, err := v.In(units.CubicMillimeters(1).Unit())
	require.NoError(t, err)
	return f
}

// requireBoundsExact fails unless the body's bounds are exactly [lo, hi]. Every
// coordinate is a small integer in mm, so decad reports them exactly.
func requireBoundsExact(t *testing.T, body *decad.Body, lo, hi r3.Vec) {
	t.Helper()
	b, err := body.Bounds()
	require.NoError(t, err)
	require.Equal(t, lo, b.Min)
	require.Equal(t, hi, b.Max)
	require.Zero(t, mmLength(t, b.Bound))
}

// requireBoundsWithin fails unless each bound coordinate is within decad's Box
// bound plus slack of the analytic one.
func requireBoundsWithin(t *testing.T, body *decad.Body, lo, hi r3.Vec, slack float64) {
	t.Helper()
	b, err := body.Bounds()
	require.NoError(t, err)
	require.InDelta(t, lo.X, b.Min.X, boxTol(t, b, slack))
	require.InDelta(t, lo.Y, b.Min.Y, boxTol(t, b, slack))
	require.InDelta(t, lo.Z, b.Min.Z, boxTol(t, b, slack))
	require.InDelta(t, hi.X, b.Max.X, boxTol(t, b, slack))
	require.InDelta(t, hi.Y, b.Max.Y, boxTol(t, b, slack))
	require.InDelta(t, hi.Z, b.Max.Z, boxTol(t, b, slack))
}

// TestNames catches a catalogue that drops or reorders a fixture.
func TestNames(t *testing.T) {
	require.Equal(t, []string{"box", "plate-hole", "cylinder-rotated", "cavity", "cone", "sheet-open", "rounded-box"}, fixture.Names())
}

// TestFixtureBox catches a decad regression in a plain extrusion.
func TestFixtureBox(t *testing.T) {
	body := fixture.Build(t, "box")
	requireVolume(t, body, 20*10*5)
	requireBoundsExact(t, body, r3.Vec{X: 0, Y: 0, Z: 0}, r3.Vec{X: 20, Y: 10, Z: 5})
}

// TestFixturePlateHole catches a hole that is dropped, filled or misplaced.
func TestFixturePlateHole(t *testing.T) {
	body := fixture.Build(t, "plate-hole")
	requireVolume(t, body, 40*30*4-math.Pi*5*5*4)
	requireBoundsExact(t, body, r3.Vec{X: 0, Y: 0, Z: 0}, r3.Vec{X: 40, Y: 30, Z: 4})
}

// TestFixtureCylinderRotated catches a rotation that is lost or applied about
// the wrong axis. The expected box comes from the cylinder's axis direction
// d: along coordinate i the disc contributes r*sqrt(1-d_i^2) either side of
// the axis segment.
func TestFixtureCylinderRotated(t *testing.T) {
	const radius, height = 6.0, 30.0
	body := fixture.Build(t, "cylinder-rotated")
	requireVolume(t, body, math.Pi*radius*radius*height)

	d := fixture.CylinderRotation(t).ApplyDir(r3.Vec{X: 0, Y: 0, Z: 1})
	require.Greater(t, math.Abs(d.X), 0.05, "axis must be off the world Z-X plane")
	require.Greater(t, math.Abs(d.Y), 0.05, "axis must be off the world Y-Z plane")
	require.Less(t, math.Abs(d.Z), 0.99, "axis must be off the world Z axis")

	extent := func(di float64) (float64, float64) {
		half := radius * math.Sqrt(1-di*di)
		return min(0, height*di) - half, max(0, height*di) + half
	}
	x0, x1 := extent(d.X)
	y0, y1 := extent(d.Y)
	z0, z1 := extent(d.Z)
	requireBoundsWithin(t, body, r3.Vec{X: x0, Y: y0, Z: z0}, r3.Vec{X: x1, Y: y1, Z: z1}, vtest.Bound(height, 16))
}

// TestFixtureCavity catches a hollow body whose void is dropped or whose wall
// thickness is wrong: the cube minus the 10 mm inner cube.
func TestFixtureCavity(t *testing.T) {
	body := fixture.Build(t, "cavity")
	requireVolume(t, body, 20*20*20-10*10*10)
	requireBoundsExact(t, body, r3.Vec{X: 0, Y: 0, Z: 0}, r3.Vec{X: 20, Y: 20, Z: 20})
}

// TestFixtureCone catches a revolve that misses the frustum's radii or height:
// V = pi*h/3 * (R^2 + R*r + r^2). The axis is the sketch's V axis, world Y.
func TestFixtureCone(t *testing.T) {
	body := fixture.Build(t, "cone")
	requireVolume(t, body, math.Pi*15/3*(10*10+10*5+5*5))
	requireBoundsWithin(t, body, r3.Vec{X: -10, Y: 0, Z: -10}, r3.Vec{X: 10, Y: 15, Z: 10}, vtest.Bound(15, 4))
}

// TestSTEPCatalogue catches header fields that vary between calls or runs, a
// memo that hands every caller the same slice, and a fixture decad cannot
// write.
func TestSTEPCatalogue(t *testing.T) {
	for _, name := range fixture.Names() {
		t.Run(name, func(t *testing.T) {
			first := fixture.STEP(t, name)
			require.True(t, bytes.HasPrefix(first, []byte("ISO-10303-21;")))
			require.Contains(t, string(first), "FILE_NAME('"+name+"','1970-01-01T00:00:00Z'")

			// A caller that edits its copy, as the hostile set does, must not
			// change what the next caller sees.
			first[0] ^= 0xff
			second := fixture.STEP(t, name)
			require.Equal(t, byte('I'), second[0])
			require.True(t, bytes.Equal(second, fixture.STEP(t, name)))
		})
	}
}

// TestFixtureRoundedBox catches fillets that are dropped, on the wrong edges or
// of the wrong radius: the cross-section is the 10 x 5 rectangle less four
// corners of r^2 (1 - pi/4), extruded 20 mm.
func TestFixtureRoundedBox(t *testing.T) {
	body := fixture.Build(t, "rounded-box")
	requireVolume(t, body, 20*(50-4*4*(1-math.Pi/4)))
	requireBoundsExact(t, body, r3.Vec{X: 0, Y: 0, Z: 0}, r3.Vec{X: 20, Y: 10, Z: 5})
}

// TestFixtureSheetOpen catches a chain extrusion that comes back as a solid, or
// with the wrong wall extent: two planar walls, 20 and 10 mm wide, 5 mm tall.
func TestFixtureSheetOpen(t *testing.T) {
	body := fixture.Build(t, "sheet-open")
	require.Equal(t, decad.BodySheet, body.Kind())
	requireBoundsExact(t, body, r3.Vec{X: 0, Y: 0, Z: 0}, r3.Vec{X: 20, Y: 10, Z: 5})
	area, err := body.Area()
	require.NoError(t, err)
	require.InDelta(t, (20+10)*5, mmSquared(t, area.Value), areaTol(t, area, 150))
}

// areaTol is decad's bound on the area plus the float64 rounding of want.
func areaTol(t testing.TB, area decad.Measurement, want float64) float64 {
	t.Helper()
	return mmSquared(t, area.Bound) + vtest.Bound(want, 4)
}

// mmSquared reads an area quantity in mm².
func mmSquared(t testing.TB, v units.Value) float64 {
	t.Helper()
	f, err := v.In(units.SquareMillimeters(1).Unit())
	require.NoError(t, err)
	return f
}

// TestWireCatalogue catches a fixture whose frame magic moves to another writer
// path, a memo that hands every caller the same slice, and a fixture decad
// cannot write.
func TestWireCatalogue(t *testing.T) {
	magic := map[string]string{
		"box": "DCS1", "plate-hole": "DCS1", "cylinder-rotated": "DCS1", "cavity": "DCS2",
		"cone": "DCS2", "sheet-open": "DCS4", "rounded-box": "DCS1",
	}
	for _, name := range fixture.Names() {
		t.Run(name, func(t *testing.T) {
			first := fixture.Wire(t, name)
			require.Equal(t, magic[name], string(first[:4]))

			first[0] ^= 0xff
			second := fixture.Wire(t, name)
			require.Equal(t, magic[name], string(second[:4]))
			require.True(t, bytes.Equal(second, fixture.Wire(t, name)))
		})
	}
}
