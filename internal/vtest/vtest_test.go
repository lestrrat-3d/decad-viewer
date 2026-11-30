package vtest_test

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// recorder embeds the real testing.TB, which cannot be implemented from
// scratch outside package testing, and records failures instead of stopping.
type recorder struct {
	testing.TB
	reports []string
}

func newRecorder(t testing.TB) *recorder {
	return &recorder{TB: t, reports: nil}
}

func (r *recorder) Helper() {}

func (r *recorder) Errorf(format string, args ...any) {
	r.reports = append(r.reports, fmt.Sprintf(format, args...))
}

func (r *recorder) Fatalf(format string, args ...any) {
	r.reports = append(r.reports, fmt.Sprintf(format, args...))
}

func (r *recorder) FailNow() {}

// entries counts the report lines that list one differing item.
func (r *recorder) entries() int {
	n := 0
	for _, rep := range r.reports {
		for line := range strings.SplitSeq(rep, "\n") {
			if strings.HasPrefix(line, "\t") {
				n++
			}
		}
	}
	return n
}

func vecs(n int, shift float64) []r3.Vec {
	out := make([]r3.Vec, n)
	for i := range out {
		out[i] = r3.Vec{X: float64(i) + shift, Y: 1, Z: 2}
	}
	return out
}

// TestBound catches a changed formula: ops * 2^-52 * scale.
func TestBound(t *testing.T) {
	// Powers of two and small integers keep every step exact.
	require.Equal(t, 0x1p-52, vtest.Bound(1, 1))
	require.Equal(t, 12*0x1p-52, vtest.Bound(-3, 4))
	require.Equal(t, 0.0, vtest.Bound(5, 0))
}

// TestAllocBudget catches a budget check that never fails and one that
// fails on small allocations.
func TestAllocBudget(t *testing.T) {
	var sink []byte
	vtest.AllocBudget(t, 1<<30, func() { sink = make([]byte, 1<<10) })
	require.Len(t, sink, 1<<10)

	rec := newRecorder(t)
	vtest.AllocBudget(rec, 1<<10, func() { sink = make([]byte, 1<<20) })
	require.Len(t, rec.reports, 1)
	require.Len(t, sink, 1<<20)
}

// TestRequireSameVertices catches a helper that accepts differing vertices or
// dumps every one of them.
func TestRequireSameVertices(t *testing.T) {
	vtest.RequireSameVertices(t, vecs(1000, 0), vecs(1000, 0))

	rec := newRecorder(t)
	vtest.RequireSameVertices(rec, vecs(1000, 0), vecs(1000, 0.5))
	require.Len(t, rec.reports, 1)
	require.Equal(t, 8, rec.entries())
	require.Contains(t, rec.reports[0], "1000 differing")

	rec = newRecorder(t)
	vtest.RequireSameVertices(rec, vecs(3, 0), vecs(2, 0))
	require.Len(t, rec.reports, 1)
	require.Contains(t, rec.reports[0], "want 3, got 2")
}

// TestRequireSameVerticesSignedZeroAndNaN pins that -0 equals +0 and that a
// NaN equals the same NaN, so a mesh containing NaN fails by the value check
// and not by an unreportable comparison.
func TestRequireSameVerticesSignedZeroAndNaN(t *testing.T) {
	vtest.RequireSameVertices(t, []r3.Vec{{X: 0, Y: 0, Z: 0}}, []r3.Vec{{X: math.Copysign(0, -1), Y: 0, Z: 0}})
	vtest.RequireSameVertices(t, []r3.Vec{{X: math.NaN(), Y: 0, Z: 0}}, []r3.Vec{{X: math.NaN(), Y: 0, Z: 0}})
}

// TestRequireSameTriangles catches a helper that accepts differing index
// triples or dumps every one of them.
func TestRequireSameTriangles(t *testing.T) {
	mk := func(n, shift int) [][3]int {
		out := make([][3]int, n)
		for i := range out {
			out[i] = [3]int{i + shift, 1, 2}
		}
		return out
	}
	vtest.RequireSameTriangles(t, mk(1000, 0), mk(1000, 0))

	rec := newRecorder(t)
	vtest.RequireSameTriangles(rec, mk(1000, 0), mk(1000, 1))
	require.Len(t, rec.reports, 1)
	require.Equal(t, 8, rec.entries())
	require.Contains(t, rec.reports[0], "1000 differing")
}

// fan returns a triangle fan over n+2 distinct vertices: n triangles.
func fan(n int) ([]r3.Vec, [][3]int) {
	v := make([]r3.Vec, n+2)
	for i := range v {
		v[i] = r3.Vec{X: float64(i), Y: float64(i * i), Z: 0.5}
	}
	tri := make([][3]int, n)
	for i := range tri {
		tri[i] = [3]int{0, i + 1, i + 2}
	}
	return v, tri
}

// TestRequireSameTriangleSetIgnoresNumbering catches a helper that depends on
// vertex order, triangle order or the rotation a triangle starts at.
func TestRequireSameTriangleSetIgnoresNumbering(t *testing.T) {
	wantV, wantT := fan(50)

	// Reverse the vertex array, remap the indices, reverse the triangle list,
	// and rotate each triangle's starting vertex.
	n := len(wantV)
	gotV := make([]r3.Vec, n)
	for i, v := range wantV {
		gotV[n-1-i] = v
	}
	gotT := make([][3]int, len(wantT))
	for i, tri := range wantT {
		a, b, c := n-1-tri[0], n-1-tri[1], n-1-tri[2]
		gotT[len(wantT)-1-i] = [3]int{b, c, a}
	}
	vtest.RequireSameTriangleSet(t, wantV, wantT, gotV, gotT)
}

// TestRequireSameTriangleSetFailures catches a helper that accepts a flipped
// triangle, a missing triangle or a moved vertex, or that reports more than 8
// unmatched triangles per side.
func TestRequireSameTriangleSetFailures(t *testing.T) {
	wantV, wantT := fan(1000)

	t.Run("flipped winding", func(t *testing.T) {
		gotT := [][3]int{{0, 2, 1}}
		rec := newRecorder(t)
		vtest.RequireSameTriangleSet(rec, wantV[:3], [][3]int{{0, 1, 2}}, wantV[:3], gotT)
		require.Len(t, rec.reports, 1)
		require.Equal(t, 2, rec.entries())
	})

	t.Run("missing triangle", func(t *testing.T) {
		rec := newRecorder(t)
		vtest.RequireSameTriangleSet(rec, wantV, wantT, wantV, wantT[1:])
		require.Len(t, rec.reports, 1)
		require.Equal(t, 1, rec.entries())
		require.Contains(t, rec.reports[0], "want 1000 triangles, got 999")
	})

	t.Run("duplicate counted once each", func(t *testing.T) {
		rec := newRecorder(t)
		vtest.RequireSameTriangleSet(rec, wantV, wantT, wantV, append(append([][3]int{}, wantT...), wantT[0]))
		require.Len(t, rec.reports, 1)
		require.Equal(t, 1, rec.entries())
	})

	t.Run("all different is bounded", func(t *testing.T) {
		movedV := make([]r3.Vec, len(wantV))
		for i, v := range wantV {
			movedV[i] = r3.Vec{X: v.X + 0.25, Y: v.Y, Z: v.Z}
		}
		rec := newRecorder(t)
		vtest.RequireSameTriangleSet(rec, wantV, wantT, movedV, wantT)
		require.Len(t, rec.reports, 1)
		require.Equal(t, 16, rec.entries())
		require.Contains(t, rec.reports[0], "1000 unmatched in want, 1000 unmatched in got")
	})

	t.Run("index out of range", func(t *testing.T) {
		rec := newRecorder(t)
		vtest.RequireSameTriangleSet(rec, wantV[:3], [][3]int{{0, 1, 2}}, wantV[:3], [][3]int{{0, 1, 9}})
		require.NotEmpty(t, rec.reports)
		require.Contains(t, rec.reports[0], "outside 3 vertices")
	})
}

// TestHash catches a hash that ignores a part or accepts a kind with no fixed
// size.
func TestHash(t *testing.T) {
	a := vtest.Hash([]r3.Vec{{X: 1, Y: 2, Z: 3}}, []uint32{7, 8})
	require.Equal(t, a, vtest.Hash([]r3.Vec{{X: 1, Y: 2, Z: 3}}, []uint32{7, 8}))
	require.NotEqual(t, a, vtest.Hash([]r3.Vec{{X: 1, Y: 2, Z: 4}}, []uint32{7, 8}))
	require.NotEqual(t, a, vtest.Hash([]r3.Vec{{X: 1, Y: 2, Z: 3}}, []uint32{7, 9}))
	require.NotEqual(t, a, vtest.Hash([]r3.Vec{{X: 1, Y: 2, Z: 3}}))

	require.Panics(t, func() { vtest.Hash(1) })
	require.Panics(t, func() { vtest.Hash("text") })
	require.Panics(t, func() { vtest.Hash([]string{"x"}) })
}
