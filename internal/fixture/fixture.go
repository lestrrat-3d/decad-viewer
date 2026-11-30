// Package fixture builds real decad bodies and their STEP encodings for
// tests. Every fixture is produced by decad itself, never written by hand.
// Production code must not import this package.
package fixture

import (
	"bytes"
	"testing"
	"time"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad/export"
	"github.com/lestrrat-3d/sketch"
	"github.com/lestrrat-3d/units"
	"github.com/stretchr/testify/require"
)

// stepTolMM is the chord tolerance handed to the STEP writer. The fixtures
// are planar, so the value does not change the output.
const stepTolMM = 0.1

// Build returns a fresh body for the named fixture. Bodies are not shared
// between calls. It fails the test for an unknown name.
func Build(t testing.TB, name string) *decad.Body {
	t.Helper()
	require.Equal(t, "box", name, "unknown fixture")

	w := sketch.NewWorld()
	s, err := w.CreateSketch(w.XY())
	require.NoError(t, err)
	rect := s.CreateRectangle(0, 0, 20, 10)
	s.Fix(rect.A)
	_, err = s.Solve(t.Context())
	require.NoError(t, err)
	profiles := s.Profiles()
	require.Len(t, profiles, 1)

	doc := decad.New()
	body, err := decad.Extrude(doc, s, profiles[0],
		decad.Distance{D: units.Millimeters(5), Dir: decad.Along}).Do(t.Context())
	require.NoError(t, err)
	return body
}

// STEP returns the STEP bytes decad writes for the named fixture. The header
// fields are fixed so the bytes are the same on every call and every run.
func STEP(t testing.TB, name string) []byte {
	t.Helper()
	var buf bytes.Buffer
	err := export.STEP(t.Context(), &buf, Build(t, name), units.Millimeters(stepTolMM),
		export.WithSTEPTimestamp(time.Unix(0, 0).UTC()),
		export.WithSTEPName(name),
		export.WithSTEPAuthor("decad-viewer"),
		export.WithSTEPOrganization("decad-viewer"),
	)
	require.NoError(t, err)
	return buf.Bytes()
}
