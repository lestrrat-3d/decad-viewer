package drawlist_test

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// keepBelow keeps z <= z0: unit normal -Z, D = -z0.
func keepBelow(z0 float64) *drawlist.Section {
	return &drawlist.Section{Normal: r3.Vec{X: 0, Y: 0, Z: -1}, D: -z0}
}

func sectioned(sec *drawlist.Section) drawlist.Style {
	st := styled(drawlist.DisplayShadedEdges, drawlist.ClearColor, drawlist.DefaultItemStyle(), drawlist.DefaultItemStyle())
	st.Section = sec
	return st
}

// TestSectionCalls catches a section that clips the wrong amount, misses the
// cap calls or caps a sheet. The box and the open sheet both have bounds
// (0,0,0) to (20,10,5), so origin (10, 5, 2.5). The plane keeping z <= 1.5
// keeps z_local <= -1 in mesh coordinates, which is -z_local >= 1: the clip
// uniform is (0, 0, -1, 1). The box gets, after its surface call, a back-face
// count, a front-face count and a cap call; the sheet only the clipped surface
// call.
func TestSectionCalls(t *testing.T) {
	b, items := builderFor(t, "box", "sheet-open")
	require.Equal(t, r3.Vec{X: 10, Y: 5, Z: 2.5}, items[0].Mesh.Origin)
	require.Equal(t, r3.Vec{X: 10, Y: 5, Z: 2.5}, items[1].Mesh.Origin)
	l := b.BuildStyled(topDown(), viewport, sectioned(keepBelow(1.5)))

	calls := pass(t, l, drawlist.PassSurfaces).Calls
	require.Len(t, calls, 5)
	boxSurface, sheetSurface := calls[0], calls[1]
	countBack, countFront, capC := calls[2], calls[3], calls[4]
	want := [4]float32{0, 0, -1, 1}
	for _, c := range []drawlist.Call{boxSurface, sheetSurface, countBack, countFront} {
		require.Equal(t, want, c.Uniforms.Clip)
	}
	require.Equal(t, [4]float32{}, capC.Uniforms.Clip, "the cap lies on the plane and is not clipped")

	// Solids draw two-sided with half-strength insides; the sheet is unchanged.
	require.False(t, boxSurface.State.CullBack)
	require.True(t, boxSurface.State.TwoSided)
	require.Equal(t, [4]float32{0.3125, 0.375, 0.4375, 1}, boxSurface.Uniforms.BackColor)
	require.False(t, sheetSurface.State.CullBack)
	require.True(t, sheetSurface.State.TwoSided)
	require.Equal(t, drawlist.SheetBackColor, sheetSurface.Uniforms.BackColor)

	require.Equal(t, drawlist.StencilCountBack, countBack.State.Stencil)
	require.True(t, countBack.State.CullFront)
	require.False(t, countBack.State.CullBack)
	require.Equal(t, drawlist.StencilCountFront, countFront.State.Stencil)
	require.True(t, countFront.State.CullBack)
	require.False(t, countFront.State.CullFront)
	for _, c := range []drawlist.Call{countBack, countFront} {
		require.False(t, c.State.DepthTest)
		require.Equal(t, drawlist.ProgramLine, c.State.Program)
		require.Equal(t, boxSurface.Count, c.Count)
		require.Equal(t, boxSurface.IndexBuffer, c.IndexBuffer)
		require.Equal(t, 0, c.Item)
	}
	require.Equal(t, drawlist.StencilCap, capC.State.Stencil)
	require.Equal(t, drawlist.TriangleList, capC.Mode)
	require.Equal(t, 6, capC.Count)
	require.Equal(t, drawlist.CapColor, capC.Uniforms.Color)
	require.True(t, capC.State.DepthTest)
	require.Less(t, capC.State.OffsetFactor, float32(0))

	// The edge pass is clipped too.
	for _, c := range pass(t, l, drawlist.PassEdges).Calls {
		require.Equal(t, want, c.Uniforms.Clip)
	}
}

// TestSectionCapQuad catches a cap quad that misses part of the cross-section
// or lies off the plane: in mesh coordinates its six vertices lie in the plane
// z_local = -1 exactly, and its rectangle covers the box's whole footprint.
func TestSectionCapQuad(t *testing.T) {
	b, items := builderFor(t, "box")
	l := b.BuildStyled(topDown(), viewport, sectioned(keepBelow(1.5)))
	capC := pass(t, l, drawlist.PassSurfaces).Calls[3]
	data := l.Buffers[capC.VertexBuffer].Data
	require.Len(t, data, 6*12)

	var xs, ys []float64
	for v := range 6 {
		f := func(i int) float64 { return float64(math.Float32frombits(binary.LittleEndian.Uint32(data[12*v+4*i:]))) }
		require.Equal(t, -1.0, f(2), "vertex %d is off the plane", v)
		xs, ys = append(xs, f(0)), append(ys, f(1))
	}
	// The footprint in mesh coordinates is x, y in [-10, 10] x [-5, 5].
	minX, maxX := slicesMinMax(xs)
	minY, maxY := slicesMinMax(ys)
	require.LessOrEqual(t, minX, -10.0)
	require.GreaterOrEqual(t, maxX, 10.0)
	require.LessOrEqual(t, minY, -5.0)
	require.GreaterOrEqual(t, maxY, 5.0)
	// A square of the bounding sphere's diameter: radius sqrt(20^2+10^2+5^2)/2.
	radius := math.Sqrt(20*20+10*10+5*5) / 2
	require.InDelta(t, 2*radius, maxX-minX, f32Slack(2*radius))
	require.InDelta(t, 2*radius, maxY-minY, f32Slack(2*radius))
	_ = items
}

// f32Slack is the float32 spacing at v: the most a value stored as float32
// differs from its float64 source, twice over for a sum of two such values.
func f32Slack(v float64) float64 {
	return 2 * float64(math.Nextafter32(float32(v), math.MaxFloat32)-float32(v))
}

func slicesMinMax(v []float64) (float64, float64) {
	lo, hi := v[0], v[0]
	for _, x := range v {
		lo, hi = min(lo, x), max(hi, x)
	}
	return lo, hi
}

// TestSectionOff catches clip uniforms and caps with no section, a plane that
// misses a body still capping it, wireframe capping, and a hidden body capped:
// none of those has a stencil call.
func TestSectionOff(t *testing.T) {
	b, _ := builderFor(t, "box", "sheet-open")
	stencil := func(l drawlist.DrawList) int {
		n := 0
		for _, c := range pass(t, l, drawlist.PassSurfaces).Calls {
			if c.State.Stencil != drawlist.StencilNone {
				n++
			}
		}
		return n
	}
	l := b.BuildStyled(topDown(), viewport, sectioned(nil))
	require.Zero(t, stencil(l))
	for _, p := range l.Passes {
		for _, c := range p.Calls {
			require.Equal(t, [4]float32{}, c.Uniforms.Clip)
		}
	}
	require.Zero(t, stencil(b.BuildStyled(topDown(), viewport, sectioned(keepBelow(9)))), "plane above the body")
	require.Equal(t, 3, stencil(b.BuildStyled(topDown(), viewport, sectioned(keepBelow(2)))))

	wire := sectioned(keepBelow(2))
	wire.Display = drawlist.DisplayWireframe
	require.Zero(t, stencil(b.BuildStyled(topDown(), viewport, wire)))

	hidden := sectioned(keepBelow(2))
	hidden.Items[0].Visible = false
	require.Zero(t, stencil(b.BuildStyled(topDown(), viewport, hidden)))
}

// TestSectionCapCache catches caps rebuilt every frame: the same plane shares
// the quad buffer by address, a moved plane builds a new one.
func TestSectionCapCache(t *testing.T) {
	b, _ := builderFor(t, "box")
	addr := func(l drawlist.DrawList) *byte {
		c := pass(t, l, drawlist.PassSurfaces).Calls[3]
		return &l.Buffers[c.VertexBuffer].Data[0]
	}
	one := b.BuildStyled(topDown(), viewport, sectioned(keepBelow(1.5)))
	two := b.BuildStyled(topDown(), viewport, sectioned(keepBelow(1.5)))
	require.Same(t, addr(one), addr(two))
	moved := b.BuildStyled(topDown(), viewport, sectioned(keepBelow(2)))
	require.NotSame(t, addr(one), addr(moved))
}
