package load_test

import (
	"bytes"
	"io/fs"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/fixture"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// TestCorpusDecode catches a decad bump that breaks frames or STEP files
// written by an older decad, a mesh that lands away from the source body, and a sheet flag
// that disagrees with the manifest. Mesh bounds sit inside the manifest's
// source bounds by at most the chord plus the sender's verification
// tolerance (STEP: the STEP writer tolerance), and outside them by at most
// rounding (STEP: the reader's chord, since chords of an arc stay inside it).
func TestCorpusDecode(t *testing.T) {
	corpus := fixture.Corpus()
	m, err := fixture.ReadManifest(corpus)
	require.NoError(t, err)

	decoded := 0
	for _, f := range m.Files {
		// The assembly has four bodies; TestAssembly* read it.
		if f.Assembly {
			continue
		}
		decoded++
		t.Run(f.Path, func(t *testing.T) {
			data, err := fs.ReadFile(corpus, f.Path)
			require.NoError(t, err)
			bodies, err := loadAll(t, data)
			require.NoError(t, err)
			require.Len(t, bodies, 1)
			b := bodies[0]
			require.Equal(t, f.Sheet, b.Sheet)

			box := b.Mesh.Bounds()
			in := b.ChordMM + fixture.WireVerificationMM
			out := vtest.Bound(100, 16)
			if f.Format == "step" {
				in = fixture.STEPToleranceMM
				out = load.STEPChordMM + vtest.Bound(100, 16)
			}
			requireWithin(t, f.Min, box.Min, in, out, 1)
			requireWithin(t, f.Max, box.Max, in, out, -1)
		})
	}
	require.Positive(t, decoded, "the corpus holds no file")
}

// requireWithin fails unless got lies within [want-out, want+in] on each axis
// of a minimum corner (sign +1), or [want-in, want+out] of a maximum corner
// (sign -1).
func requireWithin(t *testing.T, want, got r3.Vec, in, out, sign float64) {
	t.Helper()
	w := [3]float64{want.X, want.Y, want.Z}
	g := [3]float64{got.X, got.Y, got.Z}
	for i := range w {
		d := sign * (g[i] - w[i]) // positive: the mesh is inside the source box
		require.LessOrEqual(t, d, in, "axis %d: mesh is too far inside the source bounds", i)
		require.GreaterOrEqual(t, d, -out, "axis %d: mesh is outside the source bounds", i)
	}
}

func loadAll(t testing.TB, data []byte) ([]loadedBody, error) {
	t.Helper()
	return decodeAll(t, bytes.NewReader(data))
}
