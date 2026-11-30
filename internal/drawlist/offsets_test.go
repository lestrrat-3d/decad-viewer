package drawlist_test

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// offsetStyle is the default style with the box displaced by (6, 0, 2) and a
// plane keeping z <= 1.5 when sec is set.
func offsetStyle(sec *drawlist.Section) drawlist.Style {
	st := sectioned(sec)
	st.Offsets = []r3.Vec{{X: 6, Y: 0, Z: 2}}
	return st
}

// TestOffsetMatrix catches an offset that does not reach the model matrix, or
// that changes buffers: the box (origin (10, 5, 2.5)) displaced by (6, 0, 2)
// has its translation at world (16, 5, 4.5), so under the exact top-down camera
// MVP[12] is 16/16 and MVP[14] follows z = 4.5 (depth (16-4.5-1)/32*2-1). The
// buffers are the undisplaced build's buffers, by address.
func TestOffsetMatrix(t *testing.T) {
	b, _ := builderFor(t, "box")
	plain := b.BuildStyled(topDown(), viewport, drawlist.DefaultStyle())
	st := drawlist.DefaultStyle()
	st.Offsets = []r3.Vec{{X: 6, Y: 0, Z: 2}}
	l := b.BuildStyled(topDown(), viewport, st)

	for _, p := range []string{drawlist.PassSurfaces, drawlist.PassEdges} {
		u := pass(t, l, p).Calls[0].Uniforms
		require.Equal(t, float32(16.0/16), u.MVP[12], p)
		require.Equal(t, float32(5.0/8), u.MVP[13], p)
		require.Equal(t, float32((16-4.5-1)/32*2-1), u.MVP[14], p)
	}
	require.Len(t, l.Buffers, len(plain.Buffers))
	for i := range l.Buffers {
		require.Same(t, &plain.Buffers[i].Data[0], &l.Buffers[i].Data[0], "buffer %d was rebuilt", i)
	}
}

// TestOffsetSection catches a section plane that moves with the body: the
// plane stays at world z = 1.5. The box lifted by 2 has a world bottom at 2,
// so it is cut entirely and the plane misses it (no cap); the clip uniform is
// in mesh coordinates, n . (p - origin) with origin z = 4.5: (0, 0, -1, 3).
func TestOffsetSection(t *testing.T) {
	b, _ := builderFor(t, "box")
	l := b.BuildStyled(topDown(), viewport, offsetStyle(keepBelow(1.5)))
	calls := pass(t, l, drawlist.PassSurfaces).Calls
	require.Len(t, calls, 1, "a plane below the displaced box gives no cap calls")
	require.Equal(t, [4]float32{0, 0, -1, 3}, calls[0].Uniforms.Clip)
}

// TestOffsetCapQuad catches a cap quad built for the undisplaced body: the
// box displaced by (6, 0, 2) and cut at world z = 3.5 gets a quad that, placed
// by its displaced model matrix (origin (16, 5, 4.5)), lies exactly in z = 3.5
// and covers the displaced footprint x 6 to 26, y 0 to 10. The cache is keyed by
// the offsets: a second build with other offsets gets a new quad.
func TestOffsetCapQuad(t *testing.T) {
	b, _ := builderFor(t, "box")
	l := b.BuildStyled(topDown(), viewport, offsetStyle(keepBelow(3.5)))
	calls := pass(t, l, drawlist.PassSurfaces).Calls
	require.Len(t, calls, 4)
	capC := calls[3]
	require.Equal(t, drawlist.StencilCap, capC.State.Stencil)
	// The cut-away side: clip uses world n . p >= D, so the box clip is
	// n . (p - origin) >= D - n . origin = -3.5 + 4.5 = 1.
	require.Equal(t, [4]float32{0, 0, -1, 1}, calls[0].Uniforms.Clip)

	world := quadWorld(l.Buffers[capC.VertexBuffer].Data, r3.Vec{X: 16, Y: 5, Z: 4.5})
	minX, maxX, minY, maxY := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
	for _, p := range world {
		require.Equal(t, 3.5, p.Z)
		minX, maxX, minY, maxY = min(minX, p.X), max(maxX, p.X), min(minY, p.Y), max(maxY, p.Y)
	}
	require.LessOrEqual(t, minX, 6.0)
	require.GreaterOrEqual(t, maxX, 26.0)
	require.LessOrEqual(t, minY, 0.0)
	require.GreaterOrEqual(t, maxY, 10.0)

	st := offsetStyle(keepBelow(3.5))
	st.Offsets = []r3.Vec{{X: 0, Y: 0, Z: 2}}
	l2 := b.BuildStyled(topDown(), viewport, st)
	world = quadWorld(l2.Buffers[pass(t, l2, drawlist.PassSurfaces).Calls[3].VertexBuffer].Data, r3.Vec{X: 10, Y: 5, Z: 4.5})
	for _, p := range world {
		require.Equal(t, 3.5, p.Z, "a cached quad of other offsets was reused")
	}
	require.Less(t, world[0].X, 6.0)
}

// quadWorld returns the six quad vertices placed at origin.
func quadWorld(data []byte, origin r3.Vec) []r3.Vec {
	out := make([]r3.Vec, 0, 6)
	for v := range len(data) / 12 {
		f := func(i int) float64 { return float64(math.Float32frombits(binary.LittleEndian.Uint32(data[12*v+4*i:]))) }
		out = append(out, r3.Vec{X: f(0) + origin.X, Y: f(1) + origin.Y, Z: f(2) + origin.Z})
	}
	return out
}

// TestOffsetOverlay catches highlights left behind when the body moves: an
// overlay on item 0 is drawn with the item's displaced origin, one on no item
// (the measuring overlay) is not displaced.
func TestOffsetOverlay(t *testing.T) {
	b, _ := builderFor(t, "box")
	o := b.NewTriangleOverlay(0, []int{0, 1}, drawlist.SelectColor)
	st := drawlist.DefaultStyle()
	st.Offsets = []r3.Vec{{X: 6, Y: 0, Z: 2}}
	l := b.BuildStyled(topDown(), viewport, st, o)
	u := pass(t, l, drawlist.PassOverlays).Calls[0].Uniforms
	require.Equal(t, float32(16.0/16), u.MVP[12])
	require.Equal(t, float32((16-4.5-1)/32*2-1), u.MVP[14])
}
