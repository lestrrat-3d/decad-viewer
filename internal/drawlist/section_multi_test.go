package drawlist_test

import (
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// twoPlanes keeps z <= 1.5 and x <= 10: the first plane in Section, the second
// in ExtraSections.
func twoPlanes() drawlist.Style {
	st := sectioned(keepBelow(1.5))
	st.ExtraSections = []drawlist.Section{{Normal: r3.Vec{X: -1, Y: 0, Z: 0}, D: -10}}
	return st
}

// TestMultiSectionCalls catches a count or cap clipped by the wrong planes. The
// box (origin (10, 5, 2.5)) cut by z <= 1.5 and x <= 10 has, in mesh coordinates,
// the clip planes (0, 0, -1, 1) and (-1, 0, 0, 0). Its surface and edge calls
// carry both. Per plane it then gets a back count and a front count clipped by
// that plane alone, a cap clipped by the other plane alone, and, with more than
// one plane, a reset that is not clipped and shares the cap's quad.
func TestMultiSectionCalls(t *testing.T) {
	b, _ := builderFor(t, "box")
	l := b.BuildStyled(topDown(), viewport, twoPlanes())
	calls := pass(t, l, drawlist.PassSurfaces).Calls
	require.Len(t, calls, 9)

	z := [4]float32{0, 0, -1, 1}
	x := [4]float32{-1, 0, 0, 0}
	none := [4]float32{}
	type clips struct{ first, second [4]float32 }
	got := func(c drawlist.Call) clips { return clips{c.Uniforms.Clip, c.Uniforms.ClipMore[0]} }
	for _, c := range calls[1:] {
		require.Equal(t, [4]float32{}, c.Uniforms.ClipMore[1], "no third plane")
	}

	require.Equal(t, clips{z, x}, got(calls[0]), "surface")
	want := []struct {
		stencil drawlist.StencilMode
		clips   clips
	}{
		{drawlist.StencilCountBack, clips{z, none}},
		{drawlist.StencilCountFront, clips{z, none}},
		{drawlist.StencilCap, clips{x, none}},
		{drawlist.StencilReset, clips{none, none}},
		{drawlist.StencilCountBack, clips{x, none}},
		{drawlist.StencilCountFront, clips{x, none}},
		{drawlist.StencilCap, clips{z, none}},
		{drawlist.StencilReset, clips{none, none}},
	}
	for i, w := range want {
		c := calls[1+i]
		require.Equal(t, w.stencil, c.State.Stencil, "call %d", 1+i)
		require.Equal(t, w.clips, got(c), "call %d", 1+i)
	}
	for _, c := range pass(t, l, drawlist.PassEdges).Calls {
		require.Equal(t, clips{z, x}, got(c), "edge")
	}

	// A reset covers what its cap covers, and draws no colour and no depth.
	for _, i := range []int{3, 7} {
		capC, reset := calls[i], calls[i+1]
		require.Equal(t, capC.VertexBuffer, reset.VertexBuffer)
		require.Equal(t, capC.Count, reset.Count)
		require.False(t, reset.State.DepthTest)
		require.False(t, reset.State.PolygonOffset)
	}
	require.NotEqual(t, calls[3].VertexBuffer, calls[7].VertexBuffer, "each plane has its own quad")
}

// TestMultiSectionQuads catches a cap quad off its plane: the quad of the x
// plane lies in x_local = 0 (world x = 10) and the quad of the z plane in
// z_local = -1, every vertex exactly; a build with the same planes shares the
// quads by address.
func TestMultiSectionQuads(t *testing.T) {
	b, _ := builderFor(t, "box")
	l := b.BuildStyled(topDown(), viewport, twoPlanes())
	calls := pass(t, l, drawlist.PassSurfaces).Calls
	for _, c := range []struct {
		call int
		axis int
		at   float64
	}{{3, 2, -1}, {7, 0, 0}} {
		data := l.Buffers[calls[c.call].VertexBuffer].Data
		require.Len(t, data, 6*12)
		for v := range 6 {
			pos := quadWorld(data[12*v:12*v+12], r3.Vec{X: 0, Y: 0, Z: 0})[0]
			require.Equal(t, c.at, [3]float64{pos.X, pos.Y, pos.Z}[c.axis], "call %d vertex %d", c.call, v)
		}
	}
	again := b.BuildStyled(topDown(), viewport, twoPlanes())
	for _, i := range []int{3, 7} {
		first := l.Buffers[calls[i].VertexBuffer].Data
		second := again.Buffers[pass(t, again, drawlist.PassSurfaces).Calls[i].VertexBuffer].Data
		require.Same(t, &first[0], &second[0])
	}
}

// TestMultiSectionLimits catches planes beyond what the shaders carry and a plane
// that misses the body: a seventh plane is ignored, a plane that misses the box
// adds no calls but still clips, and a sheet is clipped by all and capped by
// none.
func TestMultiSectionLimits(t *testing.T) {
	b, _ := builderFor(t, "box", "sheet-open")
	st := sectioned(keepBelow(1.5))
	for range 7 {
		st.ExtraSections = append(st.ExtraSections, drawlist.Section{Normal: r3.Vec{X: -1, Y: 0, Z: 0}, D: -10})
	}
	l := b.BuildStyled(topDown(), viewport, st)
	box := pass(t, l, drawlist.PassSurfaces).Calls[0]
	require.Equal(t, [4]float32{-1, 0, 0, 0}, box.Uniforms.ClipMore[drawlist.MaxSections-2], "the sixth plane is the last")
	// 1 + 1 sheet + 6 planes x (2 counts + cap + reset).
	require.Len(t, pass(t, l, drawlist.PassSurfaces).Calls, 2+6*4)

	miss := sectioned(keepBelow(1.5))
	miss.ExtraSections = []drawlist.Section{{Normal: r3.Vec{X: -1, Y: 0, Z: 0}, D: 100}}
	calls := pass(t, b.BuildStyled(topDown(), viewport, miss), drawlist.PassSurfaces).Calls
	// The second plane (normal -x, D = 100) keeps x <= -100: it misses the box
	// and so has no cap quad, and it cuts the box away whole, so the first
	// plane's cap is clipped by it: mesh coordinates (-1, 0, 0, 100 + 10).
	require.Len(t, calls, 2+4, "the box and the sheet, then plane one: counts, cap and reset")
	require.Equal(t, [4]float32{-1, 0, 0, 110}, calls[len(calls)-2].Uniforms.Clip)
}
