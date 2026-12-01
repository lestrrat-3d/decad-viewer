package fixture_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"io/fs"
	"os"
	"path"
	"strings"
	"testing"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/fixture"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// update rewrites the corpus from the producer. See TestCorpusMatchesProducer.
var update = flag.Bool("update", false, "rewrite internal/fixture/testdata/corpus from the pinned decad")

// readSTEPChordMM is the chord at which decad.ReadSTEP samples curves.
const readSTEPChordMM = 0.01

// corpusFormats lists the corpus file formats: the STEP writer's output and
// the binary body interchange.
var corpusFormats = []string{"step", "dcs"}

const decadModule = "github.com/lestrrat-3d/decad"

// goMod holds what the corpus manifest must agree with in go.mod.
type goMod struct {
	decad string
	goVer string
}

// readGoMod reads the decad version and the `go` line from the viewer's root
// go.mod by line match. go.mod is the only place either is pinned.
func readGoMod(t testing.TB) goMod {
	t.Helper()
	data, err := os.ReadFile("../../go.mod")
	require.NoError(t, err)
	var g goMod
	for line := range strings.SplitSeq(string(data), "\n") {
		fields := strings.Fields(line)
		switch {
		case len(fields) == 2 && fields[0] == "go":
			g.goVer = fields[1]
		case len(fields) >= 2 && fields[len(fields)-2] == decadModule:
			g.decad = fields[len(fields)-1]
		case len(fields) >= 3 && fields[0] == "require" && fields[1] == decadModule:
			g.decad = fields[2]
		}
	}
	require.NotEmpty(t, g.decad, "decad requirement not found in go.mod")
	require.NotEmpty(t, g.goVer, "go line not found in go.mod")
	return g
}

func sum(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// corpusUnderTest is the embedded corpus. An -update run rewrites the files on
// disk after the embedded copy was compiled in, so it reads the files it wrote.
// This relies on Go running corpus_drift_amd64_test.go before this file.
func corpusUnderTest() fs.FS {
	if *update {
		return os.DirFS("testdata/corpus")
	}
	return fixture.Corpus()
}

// TestCorpusManifest catches a manifest out of step with go.mod, a file whose
// bytes changed without the manifest, a file the manifest does not list, a
// listed file that is missing, and a fixture with no current file.
func TestCorpusManifest(t *testing.T) {
	corpus := corpusUnderTest()
	m, err := fixture.ReadManifest(corpus)
	require.NoError(t, err)

	g := readGoMod(t)
	require.Equal(t, g.decad, m.Decad, "manifest decad version differs from go.mod")
	require.Equal(t, g.goVer, m.Go, "manifest go version differs from go.mod")

	listed := map[string]struct{}{}
	current := map[string]struct{}{}
	compat := map[string]struct{}{}
	for _, f := range m.Files {
		_, dup := listed[f.Path]
		require.False(t, dup, "duplicate manifest entry %s", f.Path)
		listed[f.Path] = struct{}{}
		require.Contains(t, corpusFormats, f.Format)

		data, err := fs.ReadFile(corpus, f.Path)
		require.NoError(t, err, "manifest lists a missing file")
		require.Equal(t, f.SHA256, sum(data), "sha256 mismatch for %s", f.Path)

		base := f.Fixture + "." + f.Format
		switch {
		case f.Path == "current/"+base:
			current[f.Fixture+"."+f.Format] = struct{}{}
		case strings.HasPrefix(f.Path, "compat/") && path.Base(f.Path) == base && path.Dir(path.Dir(f.Path)) == "compat":
			_, dup := compat[f.Fixture+"."+f.Format]
			require.False(t, dup, "more than one compat file for %s", base)
			compat[f.Fixture+"."+f.Format] = struct{}{}
		default:
			require.FailNow(t, "unexpected path for entry", "%s (fixture %s)", f.Path, f.Fixture)
		}
	}

	for _, name := range fixture.Names() {
		for _, format := range corpusFormats {
			_, ok := current[name+"."+format]
			require.True(t, ok, "no current %s file for fixture %s", format, name)
		}
	}

	_, ok := current[fixture.AssemblyName+".step"]
	require.True(t, ok, "no current step file for the assembly fixture")

	err = fs.WalkDir(corpus, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || p == fixture.ManifestName {
			return err
		}
		_, ok := listed[p]
		require.True(t, ok, "file %s is not in the manifest", p)
		return nil
	})
	require.NoError(t, err)
}

// TestCorpusDecodes catches STEP files from the current or an older decad that no
// longer decode, decode to the wrong place, or come back with a sheet flag the
// manifest does not record. Bounds from the manifest come from the source body
// at generation time, so the mesh must land on them within the chord.
func TestCorpusDecodes(t *testing.T) {
	corpus := corpusUnderTest()
	m, err := fixture.ReadManifest(corpus)
	require.NoError(t, err)
	require.NotEmpty(t, m.Files)

	for _, f := range m.Files {
		// The binary frames are decoded by internal/load's corpus test.
		// decad.ReadSTEP refuses an assembly; internal/load's tests read it.
		if f.Format != "step" || f.Assembly {
			continue
		}
		t.Run(f.Path, func(t *testing.T) {
			data, err := fs.ReadFile(corpus, f.Path)
			require.NoError(t, err)
			mesh, err := decad.ReadSTEP(t.Context(), bytes.NewReader(data))
			require.NoError(t, err)

			b := mesh.Bounds()
			requireInside(t, f.Min, b.Min, 1)
			requireInside(t, f.Max, b.Max, -1)

			// A sheet has no volume to read; a solid has a positive one.
			if f.Sheet {
				require.NotZero(t, mesh.Report().BoundaryEdges)
				return
			}
			vol, err := mesh.Volume()
			require.NoError(t, err)
			require.Positive(t, mmCubed(t, vol.Value))
		})
	}
}

// requireInside fails unless got lies within [want-out, want+in] on each axis
// of a minimum corner (sign +1) or [want-in, want+out] of a maximum corner
// (sign -1). A decoded mesh has vertices on the source surface, so a curved
// body's mesh sits inside the source box by at most the facet chord, and never
// outside it by more than the reader's chord and float rounding.
func requireInside(t *testing.T, want, got r3.Vec, sign float64) {
	t.Helper()
	out := readSTEPChordMM + vtest.Bound(100, 16)
	in := fixture.STEPToleranceMM + out
	w := [3]float64{want.X, want.Y, want.Z}
	g := [3]float64{got.X, got.Y, got.Z}
	for i := range w {
		d := sign * (g[i] - w[i]) // positive: the mesh is inside the source box
		require.LessOrEqual(t, d, in, "axis %d: mesh is too far inside the source bounds", i)
		require.GreaterOrEqual(t, d, -out, "axis %d: mesh is outside the source bounds", i)
	}
}
