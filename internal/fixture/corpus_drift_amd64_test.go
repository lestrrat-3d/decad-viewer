//go:build amd64

package fixture_test

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"testing"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/fixture"
	"github.com/stretchr/testify/require"
)

const corpusDir = "testdata/corpus"

// goamd64 returns the GOAMD64 level this test binary was built with.
func goamd64() string {
	info, ok := debug.ReadBuildInfo()
	if ok {
		for _, s := range info.Settings {
			if s.Key == "GOAMD64" {
				return s.Value
			}
		}
	}
	if v := os.Getenv("GOAMD64"); v != "" {
		return v
	}
	return "v1"
}

// TestCorpusMatchesProducer catches producer bytes that changed without the
// corpus being regenerated: a decad or Go bump, or a fixture edit. It runs
// only on amd64 and fails outside GOAMD64=v1, because v3 fuses multiply-add and
// the bytes may differ in the last digit. With -update it rewrites current/
// and the manifest, moving the old bytes of a changed file to
// compat/<old-decad-version>/ when that (fixture, format) has no compat file.
func TestCorpusMatchesProducer(t *testing.T) {
	require.Equal(t, "v1", goamd64(), "the corpus is generated and checked at GOAMD64=v1")
	if *update {
		updateCorpus(t)
		return
	}

	m, err := fixture.ReadManifest(fixture.Corpus())
	require.NoError(t, err)
	require.Equal(t, "amd64", m.GOARCH)
	require.Equal(t, "v1", m.GOAMD64)

	want := map[string]string{}
	for _, f := range m.Files {
		want[f.Path] = f.SHA256
	}
	for _, name := range fixture.Names() {
		for _, format := range corpusFormats {
			p := "current/" + name + "." + format
			require.Equal(t, want[p], sum(producerBytes(t, name, format)),
				"producer bytes for %s differ from the corpus; regenerate with -update", p)
		}
	}
	p := "current/" + fixture.AssemblyName + ".step"
	require.Equal(t, want[p], sum(fixture.AssemblySTEP(t)),
		"producer bytes for %s differ from the corpus; regenerate with -update", p)
}

// updateCorpus applies step 3 of the bump procedure.
func updateCorpus(t *testing.T) {
	t.Helper()
	g := readGoMod(t)

	var old fixture.Manifest
	if data, err := os.ReadFile(filepath.Join(corpusDir, fixture.ManifestName)); err == nil {
		require.NoError(t, json.Unmarshal(data, &old))
	} else {
		require.ErrorIs(t, err, fs.ErrNotExist)
	}
	oldByPath := map[string]fixture.ManifestFile{}
	for _, f := range old.Files {
		oldByPath[f.Path] = f
	}

	m := fixture.Manifest{Decad: g.decad, Go: g.goVer, GOARCH: runtime.GOARCH, GOAMD64: goamd64(), Files: nil}
	// compat files are never regenerated; carry them over unchanged.
	hasCompat := map[string]struct{}{}
	for _, f := range old.Files {
		if strings.HasPrefix(f.Path, "compat/") {
			m.Files = append(m.Files, f)
			hasCompat[f.Fixture+"."+f.Format] = struct{}{}
		}
	}

	for _, name := range fixture.Names() {
		body := fixture.Build(t, name)
		box, err := body.Bounds()
		require.NoError(t, err)
		for _, format := range corpusFormats {
			data := producerBytes(t, name, format)
			rel := "current/" + name + "." + format
			entry := fixture.ManifestFile{
				Path: rel, Fixture: name, Format: format, SHA256: sum(data),
				Min: box.Min, Max: box.Max, Sheet: body.Kind() == decad.BodySheet, Assembly: false,
			}

			if prev, ok := oldByPath[rel]; ok && prev.SHA256 != entry.SHA256 {
				if _, kept := hasCompat[name+"."+format]; !kept {
					moved := "compat/" + old.Decad + "/" + name + "." + format
					prevBytes, err := os.ReadFile(filepath.Join(corpusDir, rel))
					require.NoError(t, err)
					require.Equal(t, prev.SHA256, sum(prevBytes), "old %s does not match its manifest entry", rel)
					writeCorpusFile(t, moved, prevBytes)
					prev.Path = moved
					m.Files = append(m.Files, prev)
				}
			}
			writeCorpusFile(t, rel, data)
			m.Files = append(m.Files, entry)
		}
	}

	m.Files = append(m.Files, assemblyEntries(t, oldByPath, old.Decad, hasCompat)...)

	slices.SortFunc(m.Files, func(a, b fixture.ManifestFile) int { return strings.Compare(a.Path, b.Path) })
	out, err := json.MarshalIndent(m, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(corpusDir, fixture.ManifestName), append(out, '\n'), 0o644))
}

// assemblyEntries writes the assembly fixture's current file and returns its
// manifest entries, keeping the old bytes under compat/ as updateCorpus does for
// the other fixtures.
func assemblyEntries(t *testing.T, oldByPath map[string]fixture.ManifestFile, oldDecad string,
	hasCompat map[string]struct{},
) []fixture.ManifestFile {
	t.Helper()
	data := fixture.AssemblySTEP(t)
	rel := "current/" + fixture.AssemblyName + ".step"
	lo, hi := fixture.AssemblyBounds(fixture.AssemblyItems(t))
	entry := fixture.ManifestFile{
		Path: rel, Fixture: fixture.AssemblyName, Format: "step", SHA256: sum(data),
		Min: lo, Max: hi, Sheet: false, Assembly: true,
	}
	var kept []fixture.ManifestFile
	if prev, ok := oldByPath[rel]; ok && prev.SHA256 != entry.SHA256 {
		if _, has := hasCompat[fixture.AssemblyName+".step"]; !has {
			moved := "compat/" + oldDecad + "/" + fixture.AssemblyName + ".step"
			prevBytes, err := os.ReadFile(filepath.Join(corpusDir, rel))
			require.NoError(t, err)
			writeCorpusFile(t, moved, prevBytes)
			prev.Path = moved
			kept = append(kept, prev)
		}
	}
	writeCorpusFile(t, rel, data)
	return append(kept, entry)
}

// producerBytes returns the bytes decad writes for a fixture in a corpus
// format.
func producerBytes(t *testing.T, name, format string) []byte {
	t.Helper()
	if format == "dcs" {
		return fixture.Wire(t, name)
	}
	return fixture.STEP(t, name)
}

func writeCorpusFile(t *testing.T, rel string, data []byte) {
	t.Helper()
	full := filepath.Join(corpusDir, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
	require.NoError(t, os.WriteFile(full, data, 0o644))
}
