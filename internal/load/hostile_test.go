package load_test

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"io"
	"math"
	"testing"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/fixture"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/stretchr/testify/require"
)

// frameHeader is the decoded header of a real producer frame.
type frameHeader struct {
	magic string
	// bound is the DCS2 and DCS3 sender bound, as raw bytes.
	bound []byte
}

// splitFrame decompresses a real producer frame into its header fields and
// its payload.
func splitFrame(t testing.TB, frame []byte) (frameHeader, []byte) {
	t.Helper()
	h := frameHeader{magic: string(frame[:4]), bound: nil}
	hdr := 16
	if h.magic != "DCS1" {
		hdr = 24
		h.bound = append([]byte(nil), frame[16:24]...)
	}
	zr, err := gzip.NewReader(bytes.NewReader(frame[hdr:]))
	require.NoError(t, err)
	payload, err := io.ReadAll(zr)
	require.NoError(t, err)
	return h, payload
}

// gz compresses payload as one gzip member.
func gz(t testing.TB, payload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, err := zw.Write(payload)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

// buildFrame assembles a frame from h and an already compressed body, with
// both length fields given explicitly.
func buildFrame(h frameHeader, compressed []byte, clen, ulen uint32) []byte {
	frame := make([]byte, 0, 24+len(compressed))
	frame = append(frame, h.magic...)
	frame = binary.LittleEndian.AppendUint32(frame, clen)
	frame = binary.LittleEndian.AppendUint32(frame, ulen)
	frame = binary.LittleEndian.AppendUint32(frame, 0)
	frame = append(frame, h.bound...)
	return append(frame, compressed...)
}

// withPayload returns the frame with its payload replaced by mutate's result,
// recompressed, with both length fields rewritten so the case reaches the
// check it names and not an earlier length check.
func withPayload(t testing.TB, frame []byte, mutate func([]byte) []byte) []byte {
	t.Helper()
	h, payload := splitFrame(t, frame)
	payload = mutate(append([]byte(nil), payload...))
	c := gz(t, payload)
	return buildFrame(h, c, uint32(len(c)), uint32(len(payload)))
}

// TestHostileFraming catches panics and unbounded allocation on frames whose
// header lies: each case mutates a real producer frame and must come back as
// the named class with no bodies.
func TestHostileFraming(t *testing.T) {
	box := fixture.Wire(t, "box")
	h, payload := splitFrame(t, box)
	compressed := gz(t, payload)

	cases := []struct {
		name  string
		input []byte
		want  error
	}{
		{"header truncated to 10 bytes", box[:10], load.ErrMalformed},
		{"compressed length beyond input", buildFrame(h, compressed, uint32(len(compressed))+1, uint32(len(payload))),
			load.ErrMalformed},
		{"uncompressed length too small", buildFrame(h, compressed, uint32(len(compressed)), uint32(len(payload))-1),
			decad.ErrMalformedMesh},
		{"uncompressed length too large", buildFrame(h, compressed, uint32(len(compressed)), uint32(len(payload))+1),
			decad.ErrMalformedMesh},
		{"second gzip member appended", func() []byte {
			both := append(append([]byte(nil), compressed...), gz(t, []byte("x"))...)
			return buildFrame(h, both, uint32(len(both)), uint32(len(payload)))
		}(), decad.ErrMalformedMesh},
		{"reserved word set", func() []byte {
			f := append([]byte(nil), box...)
			f[12] = 1
			return f
		}(), decad.ErrMalformedMesh},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bodies, err := load.Decode(t.Context(), bytes.NewReader(c.input), testLimits(chordMM))
			require.ErrorIs(t, err, c.want)
			require.Nil(t, bodies)
		})
	}
}

// allocFloor is the allocation a refused frame may cost: far below the 4 GiB
// its header declares, and above what a race-instrumented run allocates.
const allocFloor = 1 << 20

// TestHostileLengthFieldAllocation catches an allocation sized by a header
// field: a frame that declares 4 GiB of compressed bytes is refused without
// allocating anything near that.
func TestHostileLengthFieldAllocation(t *testing.T) {
	box := fixture.Wire(t, "box")
	huge := append([]byte(nil), box...)
	binary.LittleEndian.PutUint32(huge[4:], math.MaxUint32)
	binary.LittleEndian.PutUint32(huge[8:], math.MaxUint32)

	lim := testLimits(chordMM)
	vtest.AllocBudget(t, allocFloor, func() {
		_, err := load.Decode(t.Context(), bytes.NewReader(huge), lim)
		require.ErrorIs(t, err, load.ErrMalformed)
	})
}

// sheetPayload offsets: two uint64 counts, then 3 float64 per vertex, then 3
// uint32 per triangle.
const sheetCountsLen = 16

// TestHostileSheetPayload catches decoder faults in the sheet payload (DCS4): a
// vertex count of 2^63, an index past the vertex count and a NaN coordinate
// are each refused by decad as malformed, and the count case allocates less
// than 4 times the decoded limit.
func TestHostileSheetPayload(t *testing.T) {
	sheet := fixture.Wire(t, "sheet-open")
	lim := testLimits(chordMM)
	lim.MaxDecodedBytes = 1 << 20

	_, payload := splitFrame(t, sheet)
	nv := binary.LittleEndian.Uint64(payload)
	indexAt := sheetCountsLen + 24*int(nv)

	mutations := map[string]func([]byte) []byte{
		"vertex count 2^63": func(p []byte) []byte {
			binary.LittleEndian.PutUint64(p, 1<<63)
			return p
		},
		"index at vertex count": func(p []byte) []byte {
			binary.LittleEndian.PutUint32(p[indexAt:], uint32(nv))
			return p
		},
		"vertex NaN": func(p []byte) []byte {
			binary.LittleEndian.PutUint64(p[sheetCountsLen:], math.Float64bits(math.NaN()))
			return p
		},
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			input := withPayload(t, sheet, mutate)
			vtest.AllocBudget(t, 4*uint64(lim.MaxDecodedBytes), func() {
				bodies, err := load.Decode(t.Context(), bytes.NewReader(input), lim)
				require.ErrorIs(t, err, decad.ErrMalformedMesh)
				require.Nil(t, bodies)
			})
		})
	}
}

// TestHostileDecodedBudget catches a per-frame limit that many frames bypass:
// three frames whose declared sizes sum past MaxDecodedBytes are ErrLimit at
// the first header over the limit, and a limit equal to the sum is accepted.
func TestHostileDecodedBudget(t *testing.T) {
	box := fixture.Wire(t, "box")
	_, payload := splitFrame(t, box)
	one := int64(len(payload))
	data := bytes.Repeat(box, 3)

	lim := testLimits(chordMM)
	lim.MaxDecodedBytes = 3 * one
	bodies, err := load.Decode(t.Context(), bytes.NewReader(data), lim)
	require.NoError(t, err)
	require.Len(t, bodies, 3)

	lim.MaxDecodedBytes = 3*one - 1
	bodies, err = load.Decode(t.Context(), bytes.NewReader(data), lim)
	require.ErrorIs(t, err, load.ErrLimit)
	require.Nil(t, bodies)

	// The limit trips before decad parses anything: a third frame that would
	// be malformed to decad is still reported as ErrLimit.
	broken := append(bytes.Repeat(box, 2), withPayload(t, box, func(p []byte) []byte { return p[:len(p)/2] })...)
	lim.MaxDecodedBytes = 2*one + 1
	_, err = load.Decode(t.Context(), bytes.NewReader(broken), lim)
	require.ErrorIs(t, err, load.ErrLimit)
}

// TestHostileBodyCount catches a frame count that is not bounded: more frames
// than MaxBodies is ErrLimit.
func TestHostileBodyCount(t *testing.T) {
	lim := testLimits(chordMM)
	lim.MaxBodies = 2
	_, err := load.Decode(t.Context(), bytes.NewReader(bytes.Repeat(fixture.Wire(t, "box"), 3)), lim)
	require.ErrorIs(t, err, load.ErrLimit)
}

// TestInputTriangleBudget catches multi-frame inputs that fit each body limit
// but exhaust the cumulative triangle budget.
func TestInputTriangleBudget(t *testing.T) {
	data := bytes.Repeat(fixture.Wire(t, "box"), 2)
	lim := testLimits(chordMM)
	lim.MaxTotalTriangles = 24
	bodies, err := load.Decode(t.Context(), bytes.NewReader(data), lim)
	require.NoError(t, err)
	require.Equal(t, 2, len(bodies))
	lim.MaxTotalTriangles--
	bodies, err = load.Decode(t.Context(), bytes.NewReader(data), lim)
	require.ErrorIs(t, err, decad.ErrMeshTooLarge)
	require.Nil(t, bodies)
}

// countingZeros yields zero bytes forever and counts them.
type countingZeros struct{ n int }

func (z *countingZeros) Read(p []byte) (int, error) {
	clear(p)
	z.n += len(p)
	return len(p), nil
}

// TestHostileInputLimit catches an unbounded read into memory: an endless
// reader is ErrLimit after at most MaxInputBytes+1 bytes were requested of it
// in whole reads of at most the buffer io.ReadAll grows to.
func TestHostileInputLimit(t *testing.T) {
	lim := testLimits(chordMM)
	lim.MaxInputBytes = 1000
	z := &countingZeros{n: 0}
	bodies, err := load.Decode(t.Context(), z, lim)
	require.ErrorIs(t, err, load.ErrLimit)
	require.Nil(t, bodies)
	require.LessOrEqual(t, z.n, int(lim.MaxInputBytes)+1)
}

// TestHostileTriangleLimit catches an over-limit body reaching later layers,
// and a limit applied after the allocation instead of before: a chord
// at MinChordMM on a plate takes more triangles than the limit, and decad refuses it
// with ErrMeshTooLarge inside a bounded allocation.
func TestHostileTriangleLimit(t *testing.T) {
	data := fixture.Wire(t, "plate-hole")
	lim := testLimits(load.MinChordMM)
	lim.MaxTriangles = 100
	lim.MaxDecodedBytes = 1 << 20

	vtest.AllocBudget(t, 4*uint64(lim.MaxDecodedBytes), func() {
		bodies, err := load.Decode(t.Context(), bytes.NewReader(data), lim)
		require.ErrorIs(t, err, decad.ErrMeshTooLarge)
		require.Nil(t, bodies)
	})
}
