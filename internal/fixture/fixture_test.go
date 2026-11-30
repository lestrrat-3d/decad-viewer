package fixture_test

import (
	"bytes"
	"testing"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/fixture"
	"github.com/lestrrat-3d/r3"
	"github.com/lestrrat-3d/units"
	"github.com/stretchr/testify/require"
)

// cubicMM reads a volume quantity in mm³.
func cubicMM(t *testing.T, v units.Value) float64 {
	t.Helper()
	f, err := v.In(units.CubicMillimeters(1).Unit())
	require.NoError(t, err)
	return f
}

// TestBoxSTEPRoundTrip catches a STEP path that loses, moves or rescales
// vertices between decad's writer and decad's reader, natively and on wasm.
func TestBoxSTEPRoundTrip(t *testing.T) {
	mesh, err := decad.ReadSTEP(t.Context(), bytes.NewReader(fixture.STEP(t, "box")))
	require.NoError(t, err)

	// Every coordinate is a small integer in mm, so equality is exact.
	b := mesh.Bounds()
	require.Equal(t, r3.Vec{X: 0, Y: 0, Z: 0}, b.Min)
	require.Equal(t, r3.Vec{X: 20, Y: 10, Z: 5}, b.Max)

	vol, err := mesh.Volume()
	require.NoError(t, err)
	require.InDelta(t, 20*10*5, cubicMM(t, vol.Value), cubicMM(t, vol.Bound))
}

// TestBoxSTEPDeterministic catches header fields that vary between calls,
// which would change every committed corpus hash.
func TestBoxSTEPDeterministic(t *testing.T) {
	first := fixture.STEP(t, "box")
	require.NotEmpty(t, first)
	require.True(t, bytes.Equal(first, fixture.STEP(t, "box")))
}
