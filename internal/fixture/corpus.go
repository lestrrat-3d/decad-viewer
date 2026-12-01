package fixture

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"

	"github.com/lestrrat-3d/r3"
)

//go:embed testdata/corpus
var corpusFS embed.FS

// ManifestName is the manifest's file name at the corpus root.
const ManifestName = "MANIFEST.json"

// Corpus returns the committed corpus, rooted at the directory that holds
// MANIFEST.json, current/ and compat/. The files were written by real decad
// producers and are never hand-edited.
func Corpus() fs.FS {
	sub, err := fs.Sub(corpusFS, "testdata/corpus")
	if err != nil {
		panic(fmt.Sprintf("fixture: embedded corpus: %v", err))
	}
	return sub
}

// Manifest describes the corpus: the toolchain that wrote the current files
// and one entry per committed file.
type Manifest struct {
	// Decad is the decad module version recorded in go.mod when current/ was
	// written.
	Decad string `json:"decad"`
	// Go is the go.mod `go` line when current/ was written.
	Go string `json:"go"`
	// GOARCH and GOAMD64 name the architecture the producer ran on. Float
	// results may differ in the last bits elsewhere, so the drift check runs
	// only there.
	GOARCH  string         `json:"goarch"`
	GOAMD64 string         `json:"goamd64"`
	Files   []ManifestFile `json:"files"`
}

// ManifestFile describes one corpus file.
type ManifestFile struct {
	// Path is relative to the corpus root: current/<name>.<ext> or
	// compat/<decad-version>/<name>.<ext>.
	Path string `json:"path"`
	// Fixture is the catalogue name the file was produced from.
	Fixture string `json:"fixture"`
	// Format is "step" or "dcs".
	Format string `json:"format"`
	// SHA256 is the lower-case hex digest of the file's bytes.
	SHA256 string `json:"sha256"`
	// Min and Max are the source body's bounds in mm.
	Min r3.Vec `json:"min"`
	Max r3.Vec `json:"max"`
	// Sheet reports whether the source body is a sheet.
	Sheet bool `json:"sheet"`
	// Assembly reports a STEP assembly written by export.STEPItems. Min and Max
	// are the union of the placed parts' bounds, and decad.ReadSTEP refuses it.
	Assembly bool `json:"assembly,omitempty"`
}

// ReadManifest decodes MANIFEST.json from the root of a corpus.
func ReadManifest(corpus fs.FS) (Manifest, error) {
	data, err := fs.ReadFile(corpus, ManifestName)
	if err != nil {
		return Manifest{}, fmt.Errorf("read %s: %w", ManifestName, err)
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, fmt.Errorf("decode %s: %w", ManifestName, err)
	}
	return m, nil
}
