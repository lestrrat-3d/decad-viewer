package load_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"math"
	"testing"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/fixture"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/r3"
	"github.com/lestrrat-3d/units"
	"github.com/stretchr/testify/require"
)

// TestSniffing catches a wrong reader being chosen, and input that is not a
// frame reaching a decad reader: an empty input, a near-miss magic and
// arbitrary bytes are all ErrMalformed. STEP input is sniffed by its header
// (see TestSTEPSniffing).
func TestSniffing(t *testing.T) {
	cases := map[string][]byte{
		"step body without header": []byte("DATA;\n#1=PRODUCT('','','',());\nENDSEC;\n"),
		"empty":                    {},
		"near magic":               append([]byte("DCS9"), make([]byte, 28)...),
		"lowercase":                append([]byte("dcs1"), make([]byte, 28)...),
		"text":                     []byte("not a body at all, but longer than a header"),
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			bodies, err := load.Decode(t.Context(), bytes.NewReader(data), testLimits(chordMM))
			require.ErrorIs(t, err, load.ErrMalformed)
			require.Nil(t, bodies)
		})
	}
}

// TestPlanarRoundTrip catches vertices lost or moved by the frame path, and a
// unit mix-up: the box keeps its exact 20 x 10 x 5 mm bounds and its volume.
func TestPlanarRoundTrip(t *testing.T) {
	b := decodeOne(t, fixture.Wire(t, "box"), testLimits(chordMM))
	require.Equal(t, "DCS1", b.Magic)
	require.False(t, b.Sheet)
	require.False(t, b.SenderBound.Present)

	// Every coordinate is a small integer in mm, so equality is exact.
	box := b.Mesh.Bounds()
	require.Equal(t, r3.Vec{X: 0, Y: 0, Z: 0}, box.Min)
	require.Equal(t, r3.Vec{X: 20, Y: 10, Z: 5}, box.Max)

	vol, bound := meshVolume(t, b.Mesh)
	require.InDelta(t, 20*10*5, vol, planarVolumeTol(bound))
}

// TestCurvedRoundTrip catches a tessellation coarser than requested and
// rotated-axis decoding errors, at the chord and at a quarter of it: the
// volume agrees with the source body's within both decad bounds and the
// sagitta term, and every triangle centroid lies within the chord of the
// source solid.
func TestCurvedRoundTrip(t *testing.T) {
	for _, name := range []string{"plate-hole", "cylinder-rotated"} {
		for _, chord := range []float64{chordMM, chordMM / 4} {
			t.Run(name, func(t *testing.T) {
				src := fixture.Build(t, name)
				b := decodeOne(t, fixture.Wire(t, name), testLimits(chord))
				require.Equal(t, chord, b.ChordMM)

				srcVol, srcBound, area := sourceVolume(t, src)
				vol, bound := meshVolume(t, b.Mesh)
				require.InDelta(t, srcVol, vol, volumeTol(srcBound, bound, area, chord))

				verts, tris := b.Mesh.Vertices(), b.Mesh.Triangles()
				for i, tri := range tris {
					var c r3.Vec
					for _, vi := range tri {
						c = c.Add(verts[vi])
					}
					c = c.Scale(1.0 / 3)
					d, err := src.DistanceToPoint(t.Context(), c, units.Millimeters(chord))
					require.NoError(t, err)
					require.LessOrEqual(t, mmLength(t, d.Value), chord+mmLength(t, d.Bound)+vtest.Bound(40, 8),
						"triangle %d centroid is too far from the source", i)
				}
			})
		}
	}
}

func mmLength(t testing.TB, v units.Value) float64 { return in(t, v, units.Millimeters(1)) }

// TestFinerToleranceRefines catches a tolerance that is not passed through, or
// a mesh cached across tolerance changes: a quarter chord gives more
// triangles and no larger volume error.
func TestFinerToleranceRefines(t *testing.T) {
	src := fixture.Build(t, "plate-hole")
	srcVol, _, _ := sourceVolume(t, src)
	data := fixture.Wire(t, "plate-hole")

	coarse := decodeOne(t, data, testLimits(chordMM))
	fine := decodeOne(t, data, testLimits(chordMM/4))
	require.Greater(t, fine.Mesh.Report().Triangles, coarse.Mesh.Report().Triangles)

	cv, _ := meshVolume(t, coarse.Mesh)
	fv, _ := meshVolume(t, fine.Mesh)
	require.LessOrEqual(t, math.Abs(srcVol-fv), math.Abs(srcVol-cv))
}

// TestConeFaceted catches a viewer that requests a tolerance below the
// sender's bound and then refuses a valid file: the cone travels as DCS2, L1
// raises the chord to the claimed bound, and the volume stays within the
// source's.
func TestConeFaceted(t *testing.T) {
	src := fixture.Build(t, "cone")
	data := fixture.Wire(t, "cone")
	require.Equal(t, "DCS2", string(data[:4]))

	const tiny = 0x1p-10
	b := decodeOne(t, data, testLimits(tiny))
	require.Equal(t, "DCS2", b.Magic)
	require.True(t, b.SenderBound.Present)
	require.Greater(t, b.SenderBound.MM, tiny)
	require.Equal(t, b.SenderBound.MM, b.ChordMM)

	srcVol, srcBound, area := sourceVolume(t, src)
	vol, bound := meshVolume(t, b.Mesh)
	require.InDelta(t, srcVol, vol, volumeTol(srcBound, bound, area, b.ChordMM))
}

// TestSenderBoundIsAClaim catches a bound shown as proven: analytic frames
// carry no claim, faceted frames carry one that stays a claim.
func TestSenderBoundIsAClaim(t *testing.T) {
	analytic := decodeOne(t, fixture.Wire(t, "box"), testLimits(chordMM))
	require.Equal(t, load.SenderBound{Present: false, MM: 0}, analytic.SenderBound)

	faceted := decodeOne(t, fixture.Wire(t, "cone"), testLimits(chordMM))
	require.True(t, faceted.SenderBound.Present)
	require.Positive(t, faceted.SenderBound.MM)
}

// TestCavityShells catches an inner void dropped by the frame path: the mesh
// has two shells and the volume of the cube minus the 10 mm inner cube.
func TestCavityShells(t *testing.T) {
	src := fixture.Build(t, "cavity")
	b := decodeOne(t, fixture.Wire(t, "cavity"), testLimits(chordMM))
	require.Equal(t, 2, b.Mesh.Report().Shells)

	srcVol, srcBound, area := sourceVolume(t, src)
	vol, bound := meshVolume(t, b.Mesh)
	require.InDelta(t, srcVol, vol, volumeTol(srcBound, bound, area, b.ChordMM))
}

// TestSheetFrame catches sheet winding flipped or a sheet treated as a solid:
// the frame is DCS4, the sheet flag is set, the triangles equal the source's
// verified tessellation as a multiset, and the boundary edge count matches.
func TestSheetFrame(t *testing.T) {
	src := fixture.Build(t, "sheet-open")
	b := decodeOne(t, fixture.Wire(t, "sheet-open"), testLimits(chordMM))
	require.Equal(t, "DCS4", b.Magic)
	require.True(t, b.Sheet)

	mesh, err := src.Tessellate(t.Context(), units.Millimeters(fixture.WireVerificationMM),
		decad.WithVerification(decad.VerifyBoundary))
	require.NoError(t, err)
	vtest.RequireSameTriangleSet(t, mesh.Vertices(), mesh.Triangles(), b.Mesh.Vertices(), b.Mesh.Triangles())

	want, err := decad.NewMeshBody(t.Context(), mesh.Vertices(), mesh.Triangles())
	require.NoError(t, err)
	require.Positive(t, want.Report().BoundaryEdges)
	require.Equal(t, want.Report().BoundaryEdges, b.Mesh.Report().BoundaryEdges)
	require.False(t, b.Mesh.Report().Closed)
}

// concat joins fixture frames into one input.
func concat(t testing.TB, names ...string) []byte {
	t.Helper()
	var out []byte
	for _, n := range names {
		out = append(out, fixture.Wire(t, n)...)
	}
	return out
}

// TestMultiFrame catches frames after the first being ignored, and a partial
// scene returned on error: three frames give three bodies in order, and a
// third frame cut short gives ErrMalformed and no bodies.
func TestMultiFrame(t *testing.T) {
	data := concat(t, "box", "plate-hole", "sheet-open")
	bodies, err := load.Decode(t.Context(), bytes.NewReader(data), testLimits(chordMM))
	require.NoError(t, err)
	require.Len(t, bodies, 3)
	require.Equal(t, r3.Vec{X: 20, Y: 10, Z: 5}, bodies[0].Mesh.Bounds().Max)
	require.Equal(t, r3.Vec{X: 40, Y: 30, Z: 4}, bodies[1].Mesh.Bounds().Max)
	require.Equal(t, r3.Vec{X: 20, Y: 10, Z: 5}, bodies[2].Mesh.Bounds().Max)
	require.True(t, bodies[2].Sheet)
	require.False(t, bodies[0].Sheet)

	bodies, err = load.Decode(t.Context(), bytes.NewReader(data[:len(data)-1]), testLimits(chordMM))
	require.ErrorIs(t, err, load.ErrMalformed)
	require.Nil(t, bodies)
}

// failReader fails the test if anything reads from it.
type failReader struct{ t testing.TB }

func (r failReader) Read([]byte) (int, error) {
	r.t.Fatalf("the reader was read after the context was cancelled")
	return 0, io.EOF
}

// TestCancellation catches work continuing after the user cancels: a
// cancelled context returns its error before the reader is touched.
func TestCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	bodies, err := load.Decode(ctx, failReader{t}, testLimits(chordMM))
	require.True(t, errors.Is(err, context.Canceled))
	require.Nil(t, bodies)
}

// TestInvalidLimits catches limits that silently admit everything: a zero
// field or a chord outside [MinChordMM, MaxChordMM] (NaN and Inf included) is ErrLimit.
func TestInvalidLimits(t *testing.T) {
	data := fixture.Wire(t, "box")
	for name, mutate := range map[string]func(*load.Limits){
		"input":     func(l *load.Limits) { l.MaxInputBytes = 0 },
		"decoded":   func(l *load.Limits) { l.MaxDecodedBytes = 0 },
		"triangles": func(l *load.Limits) { l.MaxTriangles = 0 },
		"bodies":    func(l *load.Limits) { l.MaxBodies = 0 },
		"chord":     func(l *load.Limits) { l.ChordMM = 0 },
		"chordLow":  func(l *load.Limits) { l.ChordMM = load.MinChordMM / 2 },
		"chordHigh": func(l *load.Limits) { l.ChordMM = load.MaxChordMM * 2 },
		"chordNaN":  func(l *load.Limits) { l.ChordMM = math.NaN() },
		"chordInf":  func(l *load.Limits) { l.ChordMM = math.Inf(1) },
	} {
		t.Run(name, func(t *testing.T) {
			lim := testLimits(chordMM)
			mutate(&lim)
			_, err := load.Decode(t.Context(), bytes.NewReader(data), lim)
			require.ErrorIs(t, err, load.ErrLimit)
		})
	}
}

// TestChordRangeEdges catches an off-by-one in the chord limits: the two end
// values are valid and decode at exactly that chord.
func TestChordRangeEdges(t *testing.T) {
	data := fixture.Wire(t, "box")
	for _, chord := range []float64{load.MinChordMM, load.MaxChordMM} {
		b := decodeOne(t, data, testLimits(chord))
		require.Equal(t, chord, b.ChordMM)
	}
}

// TestSTEPIgnoresChord catches the wire chord leaking into STEP input: with
// Limits.STEPChord zero the body reports STEPChordMM and has the same triangles
// whatever Limits.ChordMM says.
func TestSTEPIgnoresChord(t *testing.T) {
	data := fixture.STEP(t, "plate-hole")
	a := decodeOne(t, data, testLimits(load.MinChordMM))
	b := decodeOne(t, data, testLimits(load.MaxChordMM))
	require.Equal(t, load.STEPChordMM, a.ChordMM)
	require.Equal(t, load.STEPChordMM, b.ChordMM)
	require.Equal(t, a.Mesh.Report().Triangles, b.Mesh.Report().Triangles)
}

// TestLegacySheetFrame catches a receiver that stopped reading the DCS3 sheet
// frames older senders wrote: the committed compat file is a real DCS3 frame
// and decodes to a sheet with boundary edges.
func TestLegacySheetFrame(t *testing.T) {
	data, err := fs.ReadFile(fixture.Corpus(), "compat/v0.0.0-20261130235220-3fe5b4315942/sheet-open.dcs")
	require.NoError(t, err)
	require.Equal(t, "DCS3", string(data[:4]))
	b := decodeOne(t, data, testLimits(chordMM))
	require.Equal(t, "DCS3", b.Magic)
	require.True(t, b.Sheet)
	require.Positive(t, b.Mesh.Report().BoundaryEdges)
}
