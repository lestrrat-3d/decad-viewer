package load_test

import (
	"bytes"
	"math"
	"testing"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/fixture"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/stretchr/testify/require"
)

// stepLimits returns the test limits with the STEP chord set.
func stepLimits(chord float64) load.Limits {
	lim := testLimits(chordMM)
	lim.STEPChord = chord
	return lim
}

// plateHoleTriangles is the triangle count of the 40 x 30 x 4 plate with a
// radius 5 hole when its circular edges are cut at chord. A whole circle takes
// n = max(ceil(2*pi / (2*acos(1 - chord/r))), 3) chords (a half turn step when
// the chord reaches the radius). The two plate faces are a rectangle with an
// n-sided hole: n+4 triangles each. The four side walls are 8 triangles and the
// hole's wall is 2n, so the plate has 4n+16.
func plateHoleTriangles(chord float64) int {
	const radius = 5.0
	step := math.Pi
	if chord < radius {
		step = 2 * math.Acos(1-chord/radius)
	}
	n := max(int(math.Ceil(2*math.Pi/step)), 3)
	return 4*n + 16
}

// TestSTEPChordTriangles catches a chord that never reaches decad's STEP
// reader, or reaches it wrongly: each chord gives the computed triangle count
// of the plate with a hole, the body reports that chord, and a zero field
// keeps decad's 0.01 mm default (216 triangles).
func TestSTEPChordTriangles(t *testing.T) {
	data := fixture.STEP(t, "plate-hole")
	prev := 0
	for _, chord := range []float64{10, 2, 0.5, 0.05, load.STEPChordMM, load.MinChordMM} {
		lim := stepLimits(chord)
		if chord == load.STEPChordMM {
			lim = stepLimits(0) // the default must give the same mesh as asking for it
		}
		b := decodeOne(t, data, lim)
		require.Equal(t, chord, b.ChordMM)
		got := b.Mesh.Report().Triangles
		require.Equal(t, plateHoleTriangles(chord), got, "chord %g", chord)
		require.GreaterOrEqual(t, got, prev, "a finer chord must not give fewer triangles")
		prev = got
	}
	require.Equal(t, 216, plateHoleTriangles(load.STEPChordMM))
	explicit := decodeOne(t, data, stepLimits(load.STEPChordMM))
	require.Equal(t, 216, explicit.Mesh.Report().Triangles)
}

// TestSTEPChordVolume catches a coarse chord that cuts the wrong curve: the
// mesh volume agrees with the source body's within both decad bounds and the
// sagitta term at the chord, for a cylinder in a general pose as well.
func TestSTEPChordVolume(t *testing.T) {
	for _, name := range []string{"plate-hole", "cylinder-rotated"} {
		for _, chord := range []float64{0.5, 0.05} {
			src := fixture.Build(t, name)
			b := decodeOne(t, fixture.STEP(t, name), stepLimits(chord))
			srcVol, srcBound, area := sourceVolume(t, src)
			vol, bound := meshVolume(t, b.Mesh)
			require.InDelta(t, srcVol, vol, volumeTol(srcBound, bound, area, chord), "%s at %g", name, chord)
		}
	}
}

// TestAssemblyChord catches the chord skipped for assemblies: the plate inside
// the assembly has the computed count at each chord, and every body reports it.
func TestAssemblyChord(t *testing.T) {
	data := fixture.AssemblySTEP(t)
	coarse, err := load.Decode(t.Context(), bytes.NewReader(data), stepLimits(0.5))
	require.NoError(t, err)
	fine, err := load.Decode(t.Context(), bytes.NewReader(data), stepLimits(0.05))
	require.NoError(t, err)
	require.Equal(t, plateHoleTriangles(0.5), coarse[0].Mesh.Report().Triangles)
	require.Equal(t, plateHoleTriangles(0.05), fine[0].Mesh.Report().Triangles)
	for i := range coarse {
		require.Equal(t, 0.5, coarse[i].ChordMM)
		require.Equal(t, 0.05, fine[i].ChordMM)
	}
}

// TestSTEPChordLimits catches a STEP chord outside [MinChordMM, MaxChordMM]
// that is clamped or passed on: below, above, negative, NaN and Inf are
// ErrLimit with no bodies, and both ends of the range decode.
func TestSTEPChordLimits(t *testing.T) {
	data := fixture.STEP(t, "plate-hole")
	for name, chord := range map[string]float64{
		"low": load.MinChordMM / 2, "high": load.MaxChordMM * 2, "negative": -1,
		"nan": math.NaN(), "inf": math.Inf(1), "ninf": math.Inf(-1),
	} {
		t.Run(name, func(t *testing.T) {
			bodies, err := load.Decode(t.Context(), bytes.NewReader(data), stepLimits(chord))
			require.ErrorIs(t, err, load.ErrLimit)
			require.Nil(t, bodies)
		})
	}
	for _, chord := range []float64{load.MinChordMM, load.MaxChordMM} {
		require.Equal(t, chord, decodeOne(t, data, stepLimits(chord)).ChordMM)
	}
	// A fine chord still meets the triangle limit.
	lim := stepLimits(load.MinChordMM)
	lim.MaxTriangles = 100
	_, err := load.Decode(t.Context(), bytes.NewReader(data), lim)
	require.ErrorIs(t, err, decad.ErrMeshTooLarge)
}
