package load_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/units"
	"github.com/stretchr/testify/require"
)

// chordMM is the chord the tests tessellate curved bodies at. It is a power of
// two, so tol/4 is exact too.
const chordMM = 0.5

// testLimits returns the default limits with the chord replaced.
func testLimits(chord float64) load.Limits {
	lim := load.DefaultLimits()
	lim.ChordMM = chord
	return lim
}

// decodeOne decodes data that holds exactly one frame.
func decodeOne(t testing.TB, data []byte, lim load.Limits) load.Body {
	t.Helper()
	bodies, err := load.Decode(t.Context(), bytes.NewReader(data), lim)
	require.NoError(t, err)
	require.Len(t, bodies, 1)
	return bodies[0]
}

// loadedBody aliases the decoded body type for the corpus helpers.
type loadedBody = load.Body

// decodeAll decodes r at the test chord.
func decodeAll(t testing.TB, r io.Reader) ([]loadedBody, error) {
	t.Helper()
	return load.Decode(t.Context(), r, testLimits(chordMM))
}

func in(t testing.TB, v units.Value, unit units.Value) float64 {
	t.Helper()
	f, err := v.In(unit.Unit())
	require.NoError(t, err)
	return f
}

func mmCubed(t testing.TB, v units.Value) float64 {
	t.Helper()
	return in(t, v, units.CubicMillimeters(1))
}

func mmSquared(t testing.TB, v units.Value) float64 {
	t.Helper()
	return in(t, v, units.SquareMillimeters(1))
}

// meshVolume returns the mesh's volume in mm³ and decad's bound on it.
func meshVolume(t testing.TB, m *decad.MeshBody) (float64, float64) {
	t.Helper()
	v, err := m.Volume()
	require.NoError(t, err)
	return mmCubed(t, v.Value), mmCubed(t, v.Bound)
}

// sourceVolume returns the source body's volume in mm³, its bound, and its
// area in mm².
func sourceVolume(t testing.TB, b *decad.Body) (float64, float64, float64) {
	t.Helper()
	v, err := b.Volume()
	require.NoError(t, err)
	a, err := b.Area()
	require.NoError(t, err)
	return mmCubed(t, v.Value), mmCubed(t, v.Bound), mmSquared(t, a.Value)
}

// planarVolumeTol is decad's bound on a mesh volume plus the float64 rounding of
// a 1000 mm³ product of three integer sides (4 operations).
func planarVolumeTol(meshBound float64) float64 { return meshBound + vtest.Bound(1000, 4) }

// volumeTol is the slack a tessellated volume may differ from the source's by:
// both decad bounds plus area times chord, the most volume a chord-sagitta
// tessellation can remove.
func volumeTol(srcBound, meshBound, area, chord float64) float64 {
	return srcBound + meshBound + area*chord
}
