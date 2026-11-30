// Package vtest holds the assertion helpers the viewer's tests share. Its
// comparison helpers report counts and at most maxReported entries, so a
// failing comparison of a large mesh never dumps the whole value the way
// require.Equal does. Production code must not import this package.
package vtest

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"runtime"
	"strings"
	"testing"

	"github.com/lestrrat-3d/r3"
)

// maxReported caps the number of differing entries a failure message lists.
const maxReported = 8

// epsilon is the binary64 unit roundoff scale, 2^-52.
const epsilon = 0x1p-52

// Bound returns the rounding-error bound ops * 2^-52 * scale. scale is the
// largest magnitude feeding the computation and ops the count of rounding
// operations on its longest path. One fused multiply-add changes rounding by
// at most the same amount, so the count covers it.
func Bound(scale float64, ops int) float64 {
	return float64(ops) * epsilon * math.Abs(scale)
}

// AllocBudget runs fn and fails the test if fn allocated more than budget
// bytes, measured as the runtime.MemStats.TotalAlloc delta. The caller must
// be a top-level test that never calls t.Parallel, so no other test in the
// binary allocates during the measurement.
func AllocBudget(t testing.TB, budget uint64, fn func()) {
	t.Helper()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	got := after.TotalAlloc - before.TotalAlloc
	if got > budget {
		t.Fatalf("allocated %d bytes, budget %d bytes", got, budget)
		return
	}
}

// RequireSameVertices fails the test unless want and got hold the same
// vertices in the same order, compared exactly. The failure reports both
// lengths and at most 8 differing indices.
func RequireSameVertices(t testing.TB, want, got []r3.Vec) {
	t.Helper()
	var diffs []string
	n := min(len(want), len(got))
	count := 0
	for i := range n {
		if sameVec(want[i], got[i]) {
			continue
		}
		count++
		if len(diffs) < maxReported {
			diffs = append(diffs, fmt.Sprintf("\t[%d] want %v got %v", i, want[i], got[i]))
		}
	}
	reportIndexed(t, "vertices", len(want), len(got), count, diffs)
}

// RequireSameTriangles fails the test unless want and got hold the same index
// triples in the same order, compared exactly. The failure reports both
// lengths and at most 8 differing indices.
func RequireSameTriangles(t testing.TB, want, got [][3]int) {
	t.Helper()
	var diffs []string
	n := min(len(want), len(got))
	count := 0
	for i := range n {
		if want[i] == got[i] {
			continue
		}
		count++
		if len(diffs) < maxReported {
			diffs = append(diffs, fmt.Sprintf("\t[%d] want %v got %v", i, want[i], got[i]))
		}
	}
	reportIndexed(t, "triangles", len(want), len(got), count, diffs)
}

func reportIndexed(t testing.TB, what string, wantLen, gotLen, differing int, diffs []string) {
	t.Helper()
	if wantLen == gotLen && differing == 0 {
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s differ: want %d, got %d, %d differing indices", what, wantLen, gotLen, differing)
	if len(diffs) > 0 {
		fmt.Fprintf(&b, ", first %d:\n%s", len(diffs), strings.Join(diffs, "\n"))
	}
	t.Fatalf("%s", b.String())
}

// triKey identifies a triangle by the bit patterns of its vertex coordinates,
// rotated to start at the smallest vertex so cyclic order is kept.
type triKey [9]uint64

func sameVec(a, b r3.Vec) bool {
	return bits(a.X) == bits(b.X) && bits(a.Y) == bits(b.Y) && bits(a.Z) == bits(b.Z)
}

// bits maps -0 and +0 to one pattern; NaNs compare by their payload.
func bits(f float64) uint64 { return math.Float64bits(f + 0) }

func vecBits(v r3.Vec) [3]uint64 { return [3]uint64{bits(v.X), bits(v.Y), bits(v.Z)} }

func lessKey(a, b triKey) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

func keyOf(t testing.TB, side string, v []r3.Vec, tri [3]int) triKey {
	t.Helper()
	var p [3]r3.Vec
	for k, idx := range tri {
		if idx < 0 || idx >= len(v) {
			t.Fatalf("%s triangle index %d outside %d vertices", side, idx, len(v))
			return triKey{}
		}
		p[k] = v[idx]
	}
	// Take the smallest of the three rotations, so a triangle with a repeated
	// vertex keys the same whichever rotation it is written in.
	var best triKey
	for start := range 3 {
		var key triKey
		for k := range 3 {
			b := vecBits(p[(start+k)%3])
			copy(key[3*k:], b[:])
		}
		if start == 0 || lessKey(key, best) {
			best = key
		}
	}
	return best
}

func keyString(k triKey) string {
	var parts [3]string
	for i := range 3 {
		parts[i] = fmt.Sprintf("(%v %v %v)",
			math.Float64frombits(k[3*i]), math.Float64frombits(k[3*i+1]), math.Float64frombits(k[3*i+2]))
	}
	return strings.Join(parts[:], " ")
}

// RequireSameTriangleSet fails the test unless the two meshes hold the same
// multiset of triangles. A triangle is keyed by its vertex coordinates,
// rotated to start at its smallest vertex, so cyclic order is kept and a
// flipped triangle does not match. Vertex numbering and triangle order do not
// matter. The failure reports counts and at most 8 unmatched triangles per
// side.
func RequireSameTriangleSet(t testing.TB, wantV []r3.Vec, wantT [][3]int, gotV []r3.Vec, gotT [][3]int) {
	t.Helper()
	counts := make(map[triKey]int, len(wantT))
	wantKeys := make([]triKey, len(wantT))
	for i, tri := range wantT {
		wantKeys[i] = keyOf(t, "want", wantV, tri)
		counts[wantKeys[i]]++
	}
	var extra []triKey
	extraCount := 0
	for _, tri := range gotT {
		k := keyOf(t, "got", gotV, tri)
		if counts[k] > 0 {
			counts[k]--
			continue
		}
		extraCount++
		if len(extra) < maxReported {
			extra = append(extra, k)
		}
	}
	var missing []triKey
	missingCount := 0
	for _, k := range wantKeys {
		if counts[k] <= 0 {
			continue
		}
		counts[k]--
		missingCount++
		if len(missing) < maxReported {
			missing = append(missing, k)
		}
	}
	if extraCount == 0 && missingCount == 0 {
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "triangle sets differ: want %d triangles, got %d; %d unmatched in want, %d unmatched in got",
		len(wantT), len(gotT), missingCount, extraCount)
	for _, k := range missing {
		fmt.Fprintf(&b, "\n\twant only: %s", keyString(k))
	}
	for _, k := range extra {
		fmt.Fprintf(&b, "\n\tgot only: %s", keyString(k))
	}
	t.Fatalf("%s", b.String())
}

// Hash returns the sha256 of the little-endian encoding of parts. Each part
// must be a fixed-size value or a slice of them, in the sense of
// encoding/binary. Hash panics on any other kind, such as int or string.
func Hash(parts ...any) [32]byte {
	var buf bytes.Buffer
	for i, p := range parts {
		if binary.Size(p) < 0 {
			panic(fmt.Sprintf("vtest.Hash: part %d has unsupported type %T", i, p))
		}
		if err := binary.Write(&buf, binary.LittleEndian, p); err != nil {
			panic(fmt.Sprintf("vtest.Hash: part %d: %v", i, err))
		}
	}
	return sha256.Sum256(buf.Bytes())
}
