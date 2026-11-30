package load_test

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/fixture"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/decad/export"
	"github.com/lestrrat-3d/r3"
	"github.com/lestrrat-3d/units"
	"github.com/stretchr/testify/require"
)

// decodeSTEPOne decodes the named fixture's STEP bytes.
func decodeSTEPOne(t testing.TB, name string) load.Body {
	t.Helper()
	b := decodeOne(t, fixture.STEP(t, name), testLimits(chordMM))
	require.Equal(t, "STEP", b.Magic)
	require.Equal(t, load.STEPChordMM, b.ChordMM)
	require.False(t, b.SenderBound.Present)
	return b
}

// TestSTEPPlanarRoundTrip catches a STEP path that moves vertices or mixes up
// units: the box keeps its exact 20 x 10 x 5 mm bounds and its volume.
func TestSTEPPlanarRoundTrip(t *testing.T) {
	b := decodeSTEPOne(t, "box")
	require.False(t, b.Sheet)

	// Every coordinate is a small integer in mm and the STEP text is exact.
	box := b.Mesh.Bounds()
	require.Equal(t, r3.Vec{X: 0, Y: 0, Z: 0}, box.Min)
	require.Equal(t, r3.Vec{X: 20, Y: 10, Z: 5}, box.Max)

	vol, bound := meshVolume(t, b.Mesh)
	require.InDelta(t, 20*10*5, vol, planarVolumeTol(bound))
}

// TestSTEPCurvedRoundTrip catches a STEP path that drops or misplaces curved
// faces: the volume agrees with the source body's within both decad bounds and
// the sagitta term at the reader's fixed chord.
func TestSTEPCurvedRoundTrip(t *testing.T) {
	for _, name := range []string{"plate-hole", "cylinder-rotated"} {
		t.Run(name, func(t *testing.T) {
			src := fixture.Build(t, name)
			b := decodeSTEPOne(t, name)
			srcVol, srcBound, area := sourceVolume(t, src)
			vol, bound := meshVolume(t, b.Mesh)
			require.InDelta(t, srcVol, vol, volumeTol(srcBound, bound, area, load.STEPChordMM))
		})
	}
}

// TestSTEPCavityShells catches an inner void dropped by the STEP path: two
// shells and the volume of the cube minus the cavity.
func TestSTEPCavityShells(t *testing.T) {
	src := fixture.Build(t, "cavity")
	b := decodeSTEPOne(t, "cavity")
	require.Equal(t, 2, b.Mesh.Report().Shells)
	srcVol, srcBound, area := sourceVolume(t, src)
	vol, bound := meshVolume(t, b.Mesh)
	require.InDelta(t, srcVol, vol, volumeTol(srcBound, bound, area, load.STEPChordMM))
}

// TestSTEPSheet catches an open shell refused or closed: the sheet flag is set,
// the boundary is open, and the area is the source's within both bounds and
// 0.01 mm along the 70 mm boundary (two 5 mm ends, 30 mm top and bottom).
func TestSTEPSheet(t *testing.T) {
	src := fixture.Build(t, "sheet-open")
	b := decodeSTEPOne(t, "sheet-open")
	require.True(t, b.Sheet)
	require.Positive(t, b.Mesh.Report().BoundaryEdges)
	require.False(t, b.Mesh.Report().Closed)

	want, err := src.Area()
	require.NoError(t, err)
	got, err := b.Mesh.Area()
	require.NoError(t, err)
	const boundaryMM = 2*5 + 2*30
	require.InDelta(t, mmSquared(t, want.Value), mmSquared(t, got.Value),
		sheetAreaTol(mmSquared(t, want.Bound), mmSquared(t, got.Bound), boundaryMM))
}

// TestSTEPAssembly catches a silent empty scene: an assembly written by
// export.STEPItems is decad.ErrUnsupported and yields no bodies.
func TestSTEPAssembly(t *testing.T) {
	var buf bytes.Buffer
	items := []export.STEPItem{
		{Name: "a", Body: fixture.Build(t, "box"), Placement: r3.Identity(), Tolerance: units.Value{}, Color: nil},
		{Name: "b", Body: fixture.Build(t, "box"), Placement: r3.Identity(), Tolerance: units.Value{}, Color: nil},
	}
	require.NoError(t, export.STEPItems(t.Context(), &buf, items, units.Millimeters(fixture.STEPToleranceMM),
		export.WithSTEPTimestamp(time.Unix(0, 0).UTC()), export.WithSTEPName("assembly"),
		export.WithSTEPAuthor("decad-viewer"), export.WithSTEPOrganization("decad-viewer")))
	bodies, err := load.Decode(t.Context(), &buf, testLimits(chordMM))
	require.ErrorIs(t, err, decad.ErrUnsupported)
	require.Nil(t, bodies)
}

// TestSTEPSniffing catches the wrong reader on STEP-looking input: leading
// white space is accepted, and a file that has only the header is a decad
// refusal, not a framing fault.
func TestSTEPSniffing(t *testing.T) {
	data := append([]byte("\r\n  \t"), fixture.STEP(t, "box")...)
	b := decodeOne(t, data, testLimits(chordMM))
	require.Equal(t, "STEP", b.Magic)

	bodies, err := load.Decode(t.Context(), strings.NewReader("ISO-10303-21;\n"), testLimits(chordMM))
	require.ErrorIs(t, err, decad.ErrMalformedMesh)
	require.Nil(t, bodies)
}

// TestHostileSTEPSelfReference catches infinite recursion: a face bound that
// names itself is refused with a decad sentinel.
func TestHostileSTEPSelfReference(t *testing.T) {
	step := string(fixture.STEP(t, "box"))
	const orig = "#48=FACE_OUTER_BOUND('',#47,.T.);"
	require.Contains(t, step, orig)
	mutated := strings.Replace(step, orig, "#48=FACE_OUTER_BOUND('',#48,.T.);", 1)

	bodies, err := load.Decode(t.Context(), strings.NewReader(mutated), testLimits(chordMM))
	require.Error(t, err)
	require.True(t, classified(err), "unclassified error: %v", err)
	require.Nil(t, bodies)
}

// TestHostileSTEPTriangleLimit catches an over-limit STEP body reaching later
// layers, and a limit applied after the allocation: decad refuses it with
// ErrMeshTooLarge inside a bounded allocation.
func TestHostileSTEPTriangleLimit(t *testing.T) {
	data := fixture.STEP(t, "plate-hole")
	lim := testLimits(chordMM)
	lim.MaxTriangles = 8
	lim.MaxDecodedBytes = 1 << 20

	vtest.AllocBudget(t, 4*uint64(lim.MaxDecodedBytes), func() {
		bodies, err := load.Decode(t.Context(), bytes.NewReader(data), lim)
		require.ErrorIs(t, err, decad.ErrMeshTooLarge)
		require.Nil(t, bodies)
	})
}

// TestHostileSTEPInputLimit catches an unbounded read of STEP input: a file
// over MaxInputBytes is ErrLimit.
func TestHostileSTEPInputLimit(t *testing.T) {
	data := fixture.STEP(t, "box")
	lim := testLimits(chordMM)
	lim.MaxInputBytes = int64(len(data)) - 1
	bodies, err := load.Decode(t.Context(), bytes.NewReader(data), lim)
	require.ErrorIs(t, err, load.ErrLimit)
	require.Nil(t, bodies)
}

// sheetAreaTol is both decad bounds plus the chord times the boundary length,
// the most area a chord-sagitta tessellation can move along an edge.
func sheetAreaTol(srcBound, meshBound, boundaryMM float64) float64 {
	return srcBound + meshBound + load.STEPChordMM*boundaryMM
}
