package load_test

import (
	"bytes"
	"errors"
	"io/fs"
	"math"
	"testing"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/fixture"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/stretchr/testify/require"
)

// fuzzLimits keeps one fuzz case small: the triangle limit is what bounds the
// mesh decad allocates for a valid-looking frame.
func fuzzLimits() load.Limits {
	return load.Limits{
		MaxInputBytes:     1 << 20,
		MaxDecodedBytes:   1 << 20,
		MaxTriangles:      20_000,
		MaxTotalTriangles: 0,
		MaxBodies:         4,
		ChordMM:           chordMM,
		STEPChord:         chordMM,
	}
}

// FuzzLoadWire catches decoder panics and decompression bombs. Any bytes either
// fail in one of the documented error classes or decode to bodies whose
// coordinates are finite, whose indices are valid and whose triangle counts
// are within the limit, and no case allocates more than four times the
// decoded-bytes limit. Seeds are the corpus frames.
func FuzzLoadWire(f *testing.F) { fuzzLoad(f, "dcs") }

// FuzzLoadSTEP catches STEP parser panics and runaway recursion or allocation
// on crafted entity graphs, under the same invariants as FuzzLoadWire. Seeds
// are the corpus STEP files.
func FuzzLoadSTEP(f *testing.F) { fuzzLoad(f, "step") }

// fuzzLoad runs the shared fuzz body with the corpus files of one format as seeds.
func fuzzLoad(f *testing.F, format string) {
	corpus := fixture.Corpus()
	m, err := fixture.ReadManifest(corpus)
	require.NoError(f, err)
	for _, file := range m.Files {
		if file.Format != format {
			continue
		}
		data, err := fs.ReadFile(corpus, file.Path)
		require.NoError(f, err)
		f.Add(data)
	}

	lim := fuzzLimits()
	f.Fuzz(func(t *testing.T, data []byte) {
		var bodies []load.Body
		var err error
		vtest.AllocBudget(t, 4*uint64(lim.MaxDecodedBytes), func() {
			bodies, err = load.Decode(t.Context(), bytes.NewReader(data), lim)
		})
		if err != nil {
			require.Nil(t, bodies)
			require.True(t, classified(err), "unclassified error: %v", err)
			return
		}
		require.NotEmpty(t, bodies)
		require.LessOrEqual(t, len(bodies), lim.MaxBodies)
		for _, b := range bodies {
			requireValidMesh(t, b.Mesh, lim.MaxTriangles)
		}
	})
}

// classified reports whether err is in one of the classes Decode documents.
func classified(err error) bool {
	for _, target := range []error{
		load.ErrMalformed, load.ErrLimit,
		decad.ErrMalformedMesh, decad.ErrMeshTooLarge, decad.ErrUnsupported,
	} {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}

// requireValidMesh checks the invariants every decoded mesh has.
func requireValidMesh(t testing.TB, m *decad.MeshBody, maxTriangles int) {
	t.Helper()
	verts, tris := m.Vertices(), m.Triangles()
	require.NotEmpty(t, tris)
	require.LessOrEqual(t, len(tris), maxTriangles)
	for i, v := range verts {
		for _, c := range [3]float64{v.X, v.Y, v.Z} {
			require.False(t, math.IsNaN(c) || math.IsInf(c, 0), "vertex %d is not finite", i)
		}
	}
	for i, tri := range tris {
		for _, vi := range tri {
			require.True(t, vi >= 0 && vi < len(verts), "triangle %d index %d outside %d vertices", i, vi, len(verts))
		}
	}
}
