package meshprep_test

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"testing"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/meshprep"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// gridMesh returns an n x n grid of 2*n*n triangles in the XY plane.
func gridMesh(t testing.TB, n int) *decad.MeshBody {
	t.Helper()
	verts := make([]r3.Vec, 0, (n+1)*(n+1))
	for y := 0; y <= n; y++ {
		for x := 0; x <= n; x++ {
			verts = append(verts, r3.Vec{X: float64(x), Y: float64(y), Z: 0})
		}
	}
	var tris [][3]int
	for y := range n {
		for x := range n {
			a := y*(n+1) + x
			b, c, d := a+1, a+n+1, a+n+2
			tris = append(tris, [3]int{a, b, d}, [3]int{a, d, c})
		}
	}
	m, err := decad.NewMeshBody(t.Context(), verts, tris)
	require.NoError(t, err)
	return m
}

// TestTriangleLimit catches out-of-memory on huge meshes: a mesh over
// MaxTriangles is load.ErrLimit before Prepare copies or allocates anything
// sized by it.
func TestTriangleLimit(t *testing.T) {
	m := gridMesh(t, 200) // 80 000 triangles
	opt := meshprep.DefaultOptions()
	opt.MaxTriangles = 1000

	vtest.AllocBudget(t, 1<<16, func() {
		out, err := meshprep.Prepare(t.Context(), m, opt)
		require.ErrorIs(t, err, load.ErrLimit)
		require.Nil(t, out)
	})

	opt.MaxTriangles = m.Report().Triangles
	out, err := meshprep.Prepare(t.Context(), m, opt)
	require.NoError(t, err)
	require.Len(t, out.Indices, 3*m.Report().Triangles)
}

// TestDeterminism catches map iteration order or other hidden state changing
// the output between runs: preparing twice gives equal hashes of every array.
func TestDeterminism(t *testing.T) {
	for _, name := range []string{"plate-hole", "cavity", "sheet-open"} {
		t.Run(name, func(t *testing.T) {
			src := mesh(t, name)
			a, b := prepare(t, src), prepare(t, src)
			require.Equal(t,
				vtest.Hash(a.Positions, a.Normals, a.Indices, a.EdgeSegments),
				vtest.Hash(b.Positions, b.Normals, b.Indices, b.EdgeSegments))
		})
	}
}

// TestDegenerateTriangles catches a zero-area triangle producing a NaN normal
// or an index into nothing: it is dropped and counted, and the rest is kept.
func TestDegenerateTriangles(t *testing.T) {
	verts := []r3.Vec{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}, {X: 2, Y: 0, Z: 0}}
	tris := [][3]int{{0, 1, 2}, {0, 1, 3}, {0, 0, 1}}
	m, err := decad.NewMeshBody(t.Context(), verts, tris)
	require.NoError(t, err)

	out := prepare(t, m)
	require.Equal(t, 2, out.Degenerate)
	require.Len(t, out.Indices, 3)
	for _, n := range out.Normals {
		require.False(t, math.IsNaN(float64(n)))
	}
	require.Equal(t, r3.Vec{X: 0, Y: 0, Z: 1}, normal(out, int(out.Indices[0])))
}

// TestCancellation catches work continuing after the user cancels.
func TestCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	out, err := meshprep.Prepare(ctx, gridMesh(t, 4), meshprep.DefaultOptions())
	require.True(t, errors.Is(err, context.Canceled))
	require.Nil(t, out)
}

// TestExtentLimit catches a position that overflows float32 becoming an
// infinite coordinate on the GPU: such a mesh is load.ErrLimit.
func TestExtentLimit(t *testing.T) {
	verts := []r3.Vec{{X: 0, Y: 0, Z: 0}, {X: 1e39, Y: 0, Z: 0}, {X: 0, Y: 1e39, Z: 0}}
	m, err := decad.NewMeshBody(t.Context(), verts, [][3]int{{0, 1, 2}})
	require.NoError(t, err)
	_, err = meshprep.Prepare(t.Context(), m, meshprep.DefaultOptions())
	require.ErrorIs(t, err, load.ErrLimit)
}

// meshFromBytes builds a mesh from fuzz bytes: the first byte picks 1 to 32
// vertices, 24 bytes each give their float64 coordinates (zero-filled past the
// end), and each following 3 bytes give a triangle's indices, which may be out
// of range. decad's constructor refuses what it cannot take.
func meshFromBytes(t testing.TB, data []byte) *decad.MeshBody {
	t.Helper()
	if len(data) == 0 {
		return nil
	}
	nv := 1 + int(data[0])%32
	data = data[1:]
	verts := make([]r3.Vec, nv)
	for i := range verts {
		var c [3]float64
		for k := range c {
			if len(data) >= 8 {
				c[k] = math.Float64frombits(binary.LittleEndian.Uint64(data))
				data = data[8:]
			}
		}
		verts[i] = r3.Vec{X: c[0], Y: c[1], Z: c[2]}
	}
	var tris [][3]int
	for ; len(data) >= 3 && len(tris) < 256; data = data[3:] {
		tris = append(tris, [3]int{int(data[0]) % (nv + 2), int(data[1]) % (nv + 2), int(data[2]) % (nv + 2)})
	}
	m, err := decad.NewMeshBody(t.Context(), verts, tris)
	if err != nil {
		return nil
	}
	return m
}

func encodeMesh(verts []r3.Vec, tris [][3]byte) []byte {
	out := []byte{byte(len(verts) - 1)}
	for _, v := range verts {
		for _, c := range [3]float64{v.X, v.Y, v.Z} {
			out = binary.LittleEndian.AppendUint64(out, math.Float64bits(c))
		}
	}
	for _, tri := range tris {
		out = append(out, tri[:]...)
	}
	return out
}

// FuzzMeshPrep catches panics on odd meshes and broken output invariants:
// any mesh decad accepts either is refused with load.ErrLimit or yields
// finite positions and unit normals, indices inside the vertex arrays, and
// whole edge segments.
func FuzzMeshPrep(f *testing.F) {
	f.Add(encodeMesh([]r3.Vec{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}}, [][3]byte{{0, 1, 2}}))
	f.Add(encodeMesh(
		[]r3.Vec{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}, {X: 0, Y: 0, Z: 1}},
		[][3]byte{{0, 2, 1}, {0, 1, 3}, {1, 2, 3}, {2, 0, 3}}))
	f.Add(encodeMesh([]r3.Vec{{X: 0, Y: 0, Z: 0}, {X: 1e39, Y: 0, Z: 0}, {X: 0, Y: 1e39, Z: 0}}, [][3]byte{{0, 1, 2}}))
	f.Add(encodeMesh([]r3.Vec{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}}, [][3]byte{{0, 0, 1}, {0, 1, 1}}))

	f.Fuzz(func(t *testing.T, data []byte) {
		m := meshFromBytes(t, data)
		if m == nil {
			return
		}
		opt := meshprep.DefaultOptions()
		out, err := meshprep.Prepare(t.Context(), m, opt)
		if err != nil {
			require.ErrorIs(t, err, load.ErrLimit)
			return
		}
		nv := len(out.Positions) / 3
		require.Len(t, out.Normals, 3*nv)
		require.Len(t, out.Indices, 3*(m.Report().Triangles-out.Degenerate))
		require.Zero(t, len(out.EdgeSegments)%6)
		for _, p := range out.Positions {
			require.False(t, math.IsNaN(float64(p)) || math.IsInf(float64(p), 0))
		}
		for _, p := range out.EdgeSegments {
			require.False(t, math.IsNaN(float64(p)) || math.IsInf(float64(p), 0))
		}
		for i := range nv {
			require.InDelta(t, 1, normal(out, i).Len(), f32Bound(), "normal %d", i)
		}
		for _, idx := range out.Indices {
			require.Less(t, int(idx), nv)
		}
	})
}
