// Package fixture builds real decad bodies and their STEP encodings for
// tests. Every fixture is produced by decad itself, never written by hand.
// Production code must not import this package.
package fixture

import (
	"bytes"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad/bodywire"
	"github.com/lestrrat-3d/decad/export"
	"github.com/lestrrat-3d/units"
	"github.com/stretchr/testify/require"
)

// STEPToleranceMM is the chord tolerance in mm handed to the STEP writer. It is a fixed
// part of the fixture definition: changing it changes every STEP byte.
const STEPToleranceMM = 0.1

// WireVerificationMM is the boundary verification tolerance in mm handed to
// bodywire.Write. It is a fixed part of the fixture definition: changing it
// changes the bytes of every faceted frame.
const WireVerificationMM = 0.1

// Names returns the fixture names in catalogue order.
func Names() []string {
	names := make([]string, len(catalogue))
	for i, e := range catalogue {
		names[i] = e.name
	}
	return names
}

// Build returns a fresh body for the named fixture. Bodies are not shared
// between calls, because decad does not document bodies as safe for
// concurrent use across tests. It fails the test for an unknown name.
func Build(t testing.TB, name string) *decad.Body {
	t.Helper()
	i := slices.IndexFunc(catalogue, func(e entry) bool { return e.name == name })
	require.GreaterOrEqual(t, i, 0, "unknown fixture %q", name)
	return catalogue[i].build(t)
}

var (
	stepMu    sync.Mutex
	stepBytes = map[string][]byte{}
)

// STEP returns the STEP bytes decad writes for the named fixture. The header
// fields are fixed so the bytes are the same on every call and every run. The
// producer runs once per name and process; each call returns its own copy.
func STEP(t testing.TB, name string) []byte {
	t.Helper()
	stepMu.Lock()
	defer stepMu.Unlock()
	if b, ok := stepBytes[name]; ok {
		return slices.Clone(b)
	}
	var buf bytes.Buffer
	err := export.STEP(t.Context(), &buf, Build(t, name), units.Millimeters(STEPToleranceMM),
		export.WithSTEPTimestamp(time.Unix(0, 0).UTC()),
		export.WithSTEPName(name),
		export.WithSTEPAuthor("decad-viewer"),
		export.WithSTEPOrganization("decad-viewer"),
	)
	require.NoError(t, err)
	stepBytes[name] = buf.Bytes()
	return slices.Clone(buf.Bytes())
}

var wireBytes = map[string][]byte{}

// Wire returns the binary frame decad writes for the named fixture with
// bodywire.Write. The producer runs once per name and process; each call
// returns its own copy.
func Wire(t testing.TB, name string) []byte {
	t.Helper()
	stepMu.Lock()
	defer stepMu.Unlock()
	if b, ok := wireBytes[name]; ok {
		return slices.Clone(b)
	}
	var buf bytes.Buffer
	err := bodywire.Write(t.Context(), &buf, Build(t, name), units.Millimeters(WireVerificationMM))
	require.NoError(t, err)
	wireBytes[name] = buf.Bytes()
	return slices.Clone(buf.Bytes())
}
