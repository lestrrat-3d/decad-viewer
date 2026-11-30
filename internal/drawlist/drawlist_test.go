package drawlist_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
	"github.com/lestrrat-3d/decad-viewer/internal/fixture"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/meshprep"
	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// item decodes and prepares a fixture through the real L1 and L3.
func item(t testing.TB, name string) drawlist.Item {
	t.Helper()
	lim := load.DefaultLimits()
	lim.ChordMM = 0.5
	bodies, err := load.Decode(t.Context(), bytes.NewReader(fixture.Wire(t, name)), lim)
	require.NoError(t, err)
	require.Len(t, bodies, 1)
	mesh, err := meshprep.Prepare(t.Context(), bodies[0].Mesh, meshprep.DefaultOptions())
	require.NoError(t, err)
	return drawlist.Item{Mesh: mesh, Sheet: bodies[0].Sheet}
}

var viewport = scene.Viewport{Width: 800, Height: 400}

// topDown is the exact orthographic camera of the L2 tests: 16 mm above the
// origin, +Y up, half height 8.
func topDown() scene.Camera {
	return scene.Camera{
		Projection: scene.Orthographic,
		Eye:        r3.Vec{X: 0, Y: 0, Z: 16}, Target: r3.Vec{X: 0, Y: 0, Z: 0}, Up: r3.Vec{X: 0, Y: 1, Z: 0},
		HalfHeight: 8, FovY: 0, Near: 1, Far: 33,
	}
}

func build(t testing.TB, names ...string) (drawlist.DrawList, []drawlist.Item) {
	t.Helper()
	items := make([]drawlist.Item, len(names))
	for i, n := range names {
		items[i] = item(t, n)
	}
	return drawlist.Build(topDown(), viewport, items), items
}

func pass(t testing.TB, l drawlist.DrawList, name string) drawlist.Pass {
	t.Helper()
	for _, p := range l.Passes {
		if p.Name == name {
			return p
		}
	}
	require.FailNow(t, "pass not found", name)
	return drawlist.Pass{Name: "", Calls: nil}
}

// TestCoverage catches a missing body or an index range outside its buffer:
// each prepared mesh is drawn exactly once per pass, and every call's range
// lies inside the buffer it names.
func TestCoverage(t *testing.T) {
	l, items := build(t, "box", "plate-hole", "sheet-open")

	for _, name := range []string{drawlist.PassSurfaces, drawlist.PassEdges} {
		drawn := make([]int, len(items))
		for _, c := range pass(t, l, name).Calls {
			drawn[c.Item]++
		}
		require.Equal(t, []int{1, 1, 1}, drawn, "pass %s", name)
	}

	for _, p := range l.Passes {
		for _, c := range p.Calls {
			vb := l.Buffers[c.VertexBuffer]
			require.Equal(t, drawlist.ArrayBuffer, vb.Target)
			require.Zero(t, len(vb.Data)%c.Stride)
			vertices := len(vb.Data) / c.Stride
			if c.IndexBuffer < 0 {
				require.Equal(t, vertices, c.Count, "non-indexed call draws every vertex")
				continue
			}
			ib := l.Buffers[c.IndexBuffer]
			require.Equal(t, drawlist.ElementArrayBuffer, ib.Target)
			require.LessOrEqual(t, c.IndexOffset+4*c.Count, len(ib.Data))
			for i := range c.Count {
				idx := binary.LittleEndian.Uint32(ib.Data[c.IndexOffset+4*i:])
				require.Less(t, int(idx), vertices, "index %d", i)
			}
		}
	}
}

// TestBufferContents catches attributes uploaded in the wrong order or lost:
// the first surface vertex is the first position then the first normal, and the
// edge buffer is the segment floats.
func TestBufferContents(t *testing.T) {
	l, items := build(t, "box")
	m := items[0].Mesh
	surface := pass(t, l, drawlist.PassSurfaces).Calls[0]
	data := l.Buffers[surface.VertexBuffer].Data
	want := append(append([]float32(nil), m.Positions[:3]...), m.Normals[:3]...)
	for i, w := range want {
		require.Equal(t, w, math.Float32frombits(binary.LittleEndian.Uint32(data[4*i:])), "float %d", i)
	}

	edge := pass(t, l, drawlist.PassEdges).Calls[0]
	edata := l.Buffers[edge.VertexBuffer].Data
	require.Len(t, edata, 4*len(m.EdgeSegments))
	for i, w := range m.EdgeSegments {
		require.Equal(t, w, math.Float32frombits(binary.LittleEndian.Uint32(edata[4*i:])))
	}
}

// TestAlignment catches WebGL INVALID_OPERATION at draw time: every buffer is
// a whole number of 4-byte elements and every byte offset and stride is a
// multiple of 4, the size of a float32 and of a uint32.
func TestAlignment(t *testing.T) {
	l, _ := build(t, "box", "cavity", "sheet-open")
	for i, b := range l.Buffers {
		require.Zero(t, len(b.Data)%4, "buffer %d", i)
	}
	for _, p := range l.Passes {
		for _, c := range p.Calls {
			require.Zero(t, c.Stride%4)
			require.Zero(t, c.PositionOffset%4)
			require.Zero(t, c.IndexOffset%4)
			if c.NormalOffset >= 0 {
				require.Zero(t, c.NormalOffset%4)
			}
		}
	}
}

// TestPipelineStateByBodyKind catches sheets with missing back sides and solids
// drawn without culling: solids cull back faces, sheets do not and are
// two-sided, and both use polygon offset and depth test.
func TestPipelineStateByBodyKind(t *testing.T) {
	l, _ := build(t, "box", "sheet-open")
	calls := pass(t, l, drawlist.PassSurfaces).Calls
	require.Len(t, calls, 2)

	solid, sheet := calls[0].State, calls[1].State
	require.True(t, solid.CullBack)
	require.False(t, solid.TwoSided)
	require.False(t, sheet.CullBack)
	require.True(t, sheet.TwoSided)
	for _, s := range []drawlist.State{solid, sheet} {
		require.Equal(t, drawlist.ProgramSurface, s.Program)
		require.True(t, s.DepthTest)
		require.True(t, s.PolygonOffset)
		require.Positive(t, s.OffsetFactor)
		require.Positive(t, s.OffsetUnits)
	}
}

// TestPassOrder catches edges hidden by z-fighting or drawn through bodies:
// surfaces (polygon offset on) come before edges (depth test on, no offset),
// and highlight overlays come last.
func TestPassOrder(t *testing.T) {
	l, _ := build(t, "box")
	require.Len(t, l.Passes, 3)
	require.Equal(t, drawlist.PassSurfaces, l.Passes[0].Name)
	require.Equal(t, drawlist.PassEdges, l.Passes[1].Name)
	require.Equal(t, drawlist.PassOverlays, l.Passes[2].Name)

	for _, c := range l.Passes[1].Calls {
		require.Equal(t, drawlist.ProgramLine, c.State.Program)
		require.Equal(t, drawlist.Lines, c.Mode)
		require.True(t, c.State.DepthTest)
		require.False(t, c.State.PolygonOffset)
		require.Equal(t, drawlist.EdgeColor, c.Uniforms.Color)
	}
}

// TestMatrixUpload catches transposed matrices: the uniform's translation
// column holds the clip position of the mesh origin. The box centre (10, 5,
// 2.5) under the exact top-down camera is at clip (10/16, 5/8, (13.5-1)/32*2-1,
// 1), all exact in float32, at elements 12 to 14 of the column-major array.
func TestMatrixUpload(t *testing.T) {
	l, items := build(t, "box")
	require.Equal(t, r3.Vec{X: 10, Y: 5, Z: 2.5}, items[0].Mesh.Origin)
	u := pass(t, l, drawlist.PassSurfaces).Calls[0].Uniforms

	require.Equal(t, float32(10.0/16), u.MVP[12])
	require.Equal(t, float32(5.0/8), u.MVP[13])
	require.Equal(t, float32((13.5-1)/32*2-1), u.MVP[14])
	require.Equal(t, float32(1), u.MVP[15])
	// The x and y scales are 1/(halfHeight*aspect) and 1/halfHeight.
	require.Equal(t, float32(1.0/16), u.MVP[0])
	require.Equal(t, float32(1.0/8), u.MVP[5])
	require.Zero(t, u.MVP[1])
	require.Zero(t, u.MVP[4])
}

// TestMatrixMatchesCamera catches the composition order: the uniform equals the
// L2 camera matrix times the placement translation, converted to float32 in
// column-major order, for a perspective camera that is not axis aligned.
func TestMatrixMatchesCamera(t *testing.T) {
	it := item(t, "plate-hole")
	s := scene.Fit(scene.Bounds{Min: it.Mesh.Min, Max: it.Mesh.Max}, viewport.Aspect(), scene.Perspective)
	l := drawlist.Build(s.Camera, viewport, []drawlist.Item{it})
	got := pass(t, l, drawlist.PassSurfaces).Calls[0].Uniforms

	want := s.Camera.ViewProj(viewport.Aspect()).Mul(scene.Translation(it.Mesh.Origin))
	for i := range want {
		require.Equal(t, float32(want[i]), got.MVP[i], "element %d", i)
	}
}

// TestNormalMatrix catches a normal matrix taken from the wrong block of the
// model-view matrix: under the top-down camera, view space is world space with
// Z toward the viewer, so the matrix is the identity.
func TestNormalMatrix(t *testing.T) {
	l, _ := build(t, "box")
	u := pass(t, l, drawlist.PassSurfaces).Calls[0].Uniforms
	require.Equal(t, [9]float32{1, 0, 0, 0, 1, 0, 0, 0, 1}, u.Normal)
}

// lightTol is the float32 rounding of three squares and a sum, 4 operations at
// half an ulp (2^-24) each, plus the float64 rounding of the square root.
func lightTol() float64 { return 4*0x1p-24 + vtest.Bound(1, 4) }

// TestShadingConstants catches a model whose brightest face exceeds 1 or whose
// light is not a unit vector.
func TestShadingConstants(t *testing.T) {
	require.Equal(t, 1.0, drawlist.Ambient+drawlist.Diffuse)
	l := drawlist.LightDir
	require.InDelta(t, 1, math.Sqrt(float64(l[0]*l[0]+l[1]*l[1]+l[2]*l[2])), lightTol())
	require.Equal(t, drawlist.ClearColor, drawlist.Build(topDown(), viewport, nil).ClearColor)
}

// TestDeterminism catches flicker from unstable ordering: building twice gives
// equal hashes of every buffer and every uniform.
func TestDeterminism(t *testing.T) {
	hash := func() [32]byte {
		l, _ := build(t, "cavity", "plate-hole", "sheet-open")
		var data []byte
		for _, b := range l.Buffers {
			data = append(data, b.Data...)
		}
		parts := []any{data}
		for _, p := range l.Passes {
			for _, c := range p.Calls {
				parts = append(parts, c.Uniforms.MVP, c.Uniforms.Normal, c.Uniforms.Color,
					[]int32{int32(c.Item), int32(c.VertexBuffer), int32(c.IndexBuffer), int32(c.Count)})
			}
		}
		return vtest.Hash(parts...)
	}
	require.Equal(t, hash(), hash())
}

// TestNilMeshSkipped catches a nil mesh crashing the build.
func TestNilMeshSkipped(t *testing.T) {
	l := drawlist.Build(topDown(), viewport, []drawlist.Item{{Mesh: nil, Sheet: false}})
	require.Empty(t, l.Buffers)
	for _, p := range l.Passes {
		require.Empty(t, p.Calls)
	}
}

// TestNormalMatrixRotated catches a transposed normal matrix, which the
// identity case cannot show: a camera on the +X axis looking down -X with +Z up
// sees world +X as view +Z (toward the viewer), world +Y as view +X (right) and
// world +Z as view +Y (up). The columns are the images of the world axes.
func TestNormalMatrixRotated(t *testing.T) {
	cam := scene.Camera{
		Projection: scene.Orthographic,
		Eye:        r3.Vec{X: 16, Y: 0, Z: 0}, Target: r3.Vec{X: 0, Y: 0, Z: 0}, Up: r3.Vec{X: 0, Y: 0, Z: 1},
		HalfHeight: 8, FovY: 0, Near: 1, Far: 33,
	}
	l := drawlist.Build(cam, viewport, []drawlist.Item{item(t, "box")})
	u := pass(t, l, drawlist.PassSurfaces).Calls[0].Uniforms
	require.Equal(t, [9]float32{0, 0, 1, 1, 0, 0, 0, 1, 0}, u.Normal)
}

// TestBuilderSharesBuffers catches buffers rebuilt on every frame, which a
// backend cannot tell from changed data: two lists from one builder hold the
// same bytes at the same addresses, and differ only in uniforms.
func TestBuilderSharesBuffers(t *testing.T) {
	b := drawlist.NewBuilder([]drawlist.Item{item(t, "box")})
	first := b.Build(topDown(), viewport)
	moved := topDown()
	moved.HalfHeight = 4
	second := b.Build(moved, viewport)

	require.Len(t, first.Buffers, 3)
	for i := range first.Buffers {
		require.Same(t, &first.Buffers[i].Data[0], &second.Buffers[i].Data[0])
	}
	require.NotEqual(t, first.Passes[0].Calls[0].Uniforms.MVP, second.Passes[0].Calls[0].Uniforms.MVP)
}

// builderFor builds the fixture's items and a builder for them.
func builderFor(t testing.TB, names ...string) (*drawlist.Builder, []drawlist.Item) {
	t.Helper()
	items := make([]drawlist.Item, len(names))
	for i, n := range names {
		items[i] = item(t, n)
	}
	return drawlist.NewBuilder(items), items
}

// TestTriangleOverlay catches highlights over the wrong triangles, ranges
// outside the buffers and a wrong pipeline state: the overlay for triangles 0,
// 3 and 5 of the box reuses the box's vertex buffer, carries exactly those
// triangles' indices, blends with depth less-or-equal and offsets toward the
// eye by more than the surfaces offset away, and is drawn last.
func TestTriangleOverlay(t *testing.T) {
	b, items := builderFor(t, "box", "plate-hole")
	m := items[1].Mesh
	o := b.NewTriangleOverlay(1, []int{0, 3, 5, -1, 1 << 20}, drawlist.SelectColor)
	require.NotNil(t, o)
	l := b.Build(topDown(), viewport, o)

	require.Equal(t, drawlist.PassOverlays, l.Passes[len(l.Passes)-1].Name)
	calls := l.Passes[len(l.Passes)-1].Calls
	require.Len(t, calls, 1)
	c := calls[0]
	require.Equal(t, 9, c.Count)
	require.Equal(t, 1, c.Item)
	require.Equal(t, b.Build(topDown(), viewport).Passes[0].Calls[1].VertexBuffer, c.VertexBuffer)
	require.True(t, c.State.Overlay)
	require.True(t, c.State.DepthTest)
	require.Equal(t, drawlist.ProgramLine, c.State.Program)
	require.Less(t, c.State.OffsetFactor, float32(0))
	require.Equal(t, drawlist.SelectColor, c.Uniforms.Color)

	ib := l.Buffers[c.IndexBuffer]
	require.Equal(t, drawlist.ElementArrayBuffer, ib.Target)
	require.Len(t, ib.Data, 36)
	for i, tri := range []int{0, 3, 5} {
		for k := range 3 {
			got := binary.LittleEndian.Uint32(ib.Data[4*(3*i+k):])
			require.Equal(t, m.Indices[3*tri+k], got, "triangle %d vertex %d", tri, k)
		}
	}
	for _, s := range l.Passes[0].Calls {
		require.False(t, s.State.Overlay)
	}
}

// TestLineOverlay catches thick lines whose quad vertices lack the segment's
// other end or carry the wrong side sign: the overlay of the box's first edge
// segment has 6 vertices of 7 floats, A and B alternate as the ends, and the
// side signs run +, -, then the negated signs at the far end.
func TestLineOverlay(t *testing.T) {
	b, items := builderFor(t, "box")
	m := items[0].Mesh
	o := b.NewLineOverlay(0, []int{0, 99, -2}, drawlist.SelectColor)
	require.NotNil(t, o)
	l := b.Build(topDown(), viewport, o)
	c := l.Passes[len(l.Passes)-1].Calls[0]
	require.Equal(t, drawlist.TriangleList, c.Mode)
	require.Equal(t, drawlist.ProgramThickLine, c.State.Program)
	require.Equal(t, 6, c.Count)
	require.Equal(t, 28, c.Stride)
	require.Equal(t, 12, c.OtherOffset)
	require.Equal(t, 24, c.SideOffset)
	require.Equal(t, float32(drawlist.HighlightWidthPx), c.Uniforms.Width)
	require.Equal(t, [2]float32{float32(viewport.Width), float32(viewport.Height)}, c.Uniforms.Viewport)

	data := l.Buffers[c.VertexBuffer].Data
	require.Len(t, data, 6*28)
	f := func(v, i int) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(data[28*v+4*i:])) }
	a, bb := m.EdgeSegments[:3], m.EdgeSegments[3:6]
	ends := [6][2][]float32{{a, bb}, {a, bb}, {bb, a}, {bb, a}, {a, bb}, {bb, a}}
	sides := [6]float32{1, -1, -1, -1, -1, 1}
	for v := range 6 {
		for k := range 3 {
			require.Equal(t, ends[v][0][k], f(v, k), "vertex %d position", v)
			require.Equal(t, ends[v][1][k], f(v, 3+k), "vertex %d other", v)
		}
		require.Equal(t, sides[v], f(v, 6), "vertex %d side", v)
	}
}

// TestOverlayEmpty catches overlays built from nothing: an empty or fully out
// of range list, a bad item and a mesh without edges give nil, and Build skips
// nil.
func TestOverlayEmpty(t *testing.T) {
	b, _ := builderFor(t, "box")
	require.Nil(t, b.NewTriangleOverlay(0, nil, drawlist.SelectColor))
	require.Nil(t, b.NewTriangleOverlay(0, []int{-1, 1 << 20}, drawlist.SelectColor))
	require.Nil(t, b.NewTriangleOverlay(7, []int{0}, drawlist.SelectColor))
	require.Nil(t, b.NewLineOverlay(0, []int{-1, 1 << 20}, drawlist.SelectColor))
	require.Nil(t, b.NewLineOverlay(-1, []int{0}, drawlist.SelectColor))
	require.Empty(t, b.Build(topDown(), viewport).Passes[2].Calls)
}

// TestOverlayDeterminismAndSharing catches overlays that upload every frame or
// differ between builds: two builds with the same overlay are equal and share
// the overlay's buffers by address, and the builder's own buffers are not
// disturbed.
func TestOverlayDeterminismAndSharing(t *testing.T) {
	b, _ := builderFor(t, "box")
	o := b.NewTriangleOverlay(0, []int{0, 1}, drawlist.HoverColor)
	plain := b.Build(topDown(), viewport)
	one, two := b.Build(topDown(), viewport, o), b.Build(topDown(), viewport, o)
	require.Len(t, one.Buffers, len(plain.Buffers)+1)
	require.Same(t, &one.Buffers[len(one.Buffers)-1].Data[0], &two.Buffers[len(two.Buffers)-1].Data[0])
	require.Same(t, &plain.Buffers[0].Data[0], &one.Buffers[0].Data[0])
	require.Equal(t, one.Passes[2].Calls[0].Uniforms, two.Passes[2].Calls[0].Uniforms)
}
