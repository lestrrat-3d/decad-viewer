package drawlist_test

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
	"github.com/stretchr/testify/require"
)

var (
	red       = [4]float32{1, 0, 0, 1}
	lightGrey = [4]float32{0.875, 0.875, 0.875, 1}
)

func styled(display drawlist.DisplayMode, bg [4]float32, items ...drawlist.ItemStyle) drawlist.Style {
	return drawlist.Style{Display: display, Background: bg, Items: items, Section: nil, ExtraSections: nil, Offsets: nil}
}

// TestDisplayModes catches a mode that draws the wrong passes or states: shaded
// has surfaces only; shaded with edges adds the feature edge lines; wireframe
// has no surfaces and one depth-test-free line call per body in the body
// colour; hidden line draws flat background-coloured surfaces that write depth
// and edge lines in the contrasting colour on top.
func TestDisplayModes(t *testing.T) {
	b, _ := builderFor(t, "box")
	item := drawlist.ItemStyle{Color: red, Visible: true}
	dark := drawlist.ClearColor

	surfaces := func(l drawlist.DrawList) []drawlist.Call { return pass(t, l, drawlist.PassSurfaces).Calls }
	edges := func(l drawlist.DrawList) []drawlist.Call { return pass(t, l, drawlist.PassEdges).Calls }

	l := b.BuildStyled(topDown(), viewport, styled(drawlist.DisplayShaded, dark, item))
	require.Len(t, surfaces(l), 1)
	require.Empty(t, edges(l))
	require.Equal(t, red, surfaces(l)[0].Uniforms.Color)
	require.Equal(t, drawlist.ProgramSurface, surfaces(l)[0].State.Program)

	l = b.BuildStyled(topDown(), viewport, styled(drawlist.DisplayShadedEdges, dark, item))
	require.Len(t, surfaces(l), 1)
	require.Len(t, edges(l), 1)
	require.Equal(t, drawlist.EdgeColor, edges(l)[0].Uniforms.Color)

	l = b.BuildStyled(topDown(), viewport, styled(drawlist.DisplayWireframe, dark, item))
	require.Empty(t, surfaces(l))
	require.Len(t, edges(l), 1)
	w := edges(l)[0]
	require.Equal(t, drawlist.Lines, w.Mode)
	require.False(t, w.State.DepthTest)
	require.Equal(t, red, w.Uniforms.Color)

	l = b.BuildStyled(topDown(), viewport, styled(drawlist.DisplayHiddenLine, dark, item))
	require.Len(t, surfaces(l), 1)
	flat := surfaces(l)[0]
	require.Equal(t, drawlist.ProgramLine, flat.State.Program)
	require.Equal(t, dark, flat.Uniforms.Color)
	require.True(t, flat.State.DepthTest)
	require.True(t, flat.State.PolygonOffset)
	require.Len(t, edges(l), 1)
	require.Equal(t, lightGrey, edges(l)[0].Uniforms.Color)
	require.True(t, edges(l)[0].State.DepthTest)

	// On a light background the hidden-line edges turn dark.
	light := [4]float32{1, 1, 1, 1}
	l = b.BuildStyled(topDown(), viewport, styled(drawlist.DisplayHiddenLine, light, item))
	require.Equal(t, light, l.ClearColor)
	require.Equal(t, drawlist.EdgeColor, edges(l)[0].Uniforms.Color)
}

// TestWireframeBuffer catches a wire buffer that misses or repeats triangle
// edges: each of the box's six faces has 4 border edges and one diagonal,
// 30 distinct edges and 60 vertices, and every wire segment joins two corners
// of one triangle of the mesh.
func TestWireframeBuffer(t *testing.T) {
	b, items := builderFor(t, "box")
	m := items[0].Mesh
	l := b.BuildStyled(topDown(), viewport, styled(drawlist.DisplayWireframe, drawlist.ClearColor, drawlist.DefaultItemStyle()))
	c := pass(t, l, drawlist.PassEdges).Calls[0]
	require.Equal(t, 60, c.Count)
	data := l.Buffers[c.VertexBuffer].Data
	require.Len(t, data, 60*12)

	type pos [3]float32
	at := func(v int) pos {
		return pos{m.Positions[3*v], m.Positions[3*v+1], m.Positions[3*v+2]}
	}
	edges := map[[2]pos]struct{}{}
	for tri := range len(m.Indices) / 3 {
		for k := range 3 {
			p, q := at(int(m.Indices[3*tri+k])), at(int(m.Indices[3*tri+(k+1)%3]))
			edges[[2]pos{p, q}] = struct{}{}
			edges[[2]pos{q, p}] = struct{}{}
		}
	}
	read := func(v int) pos {
		var p pos
		for i := range p {
			p[i] = math.Float32frombits(binary.LittleEndian.Uint32(data[12*v+4*i:]))
		}
		return p
	}
	for s := range 30 {
		_, ok := edges[[2]pos{read(2 * s), read(2*s + 1)}]
		require.True(t, ok, "segment %d is not a triangle edge", s)
	}

	// The buffer is built once and shared by later lists.
	again := b.BuildStyled(topDown(), viewport, styled(drawlist.DisplayWireframe, drawlist.ClearColor, drawlist.DefaultItemStyle()))
	require.Same(t, &l.Buffers[c.VertexBuffer].Data[0], &again.Buffers[again.Passes[1].Calls[0].VertexBuffer].Data[0])
}

// TestStyleVisibilityAndColour catches a hidden body still drawn, a colour
// applied to the wrong body and a background that is not used: with the first
// of two bodies hidden only the second has calls, in its own colour, including
// its overlay, and the clear colour is the style's.
func TestStyleVisibilityAndColour(t *testing.T) {
	b, _ := builderFor(t, "box", "plate-hole")
	green := [4]float32{0, 1, 0, 1}
	bg := [4]float32{0.25, 0.5, 0.75, 1}
	style := styled(drawlist.DisplayShadedEdges, bg,
		drawlist.ItemStyle{Color: red, Visible: false}, drawlist.ItemStyle{Color: green, Visible: true})
	hidden := b.NewTriangleOverlay(0, []int{0}, drawlist.SelectColor)
	shown := b.NewTriangleOverlay(1, []int{0}, drawlist.SelectColor)
	l := b.BuildStyled(topDown(), viewport, style, hidden, shown)

	require.Equal(t, bg, l.ClearColor)
	for _, p := range l.Passes {
		for _, c := range p.Calls {
			require.Equal(t, 1, c.Item, "pass %s drew the hidden item", p.Name)
		}
	}
	require.Equal(t, green, pass(t, l, drawlist.PassSurfaces).Calls[0].Uniforms.Color)
	require.Len(t, pass(t, l, drawlist.PassOverlays).Calls, 1)

	// An item the style does not mention uses the default.
	l = b.BuildStyled(topDown(), viewport, styled(drawlist.DisplayShaded, bg, drawlist.ItemStyle{Color: red, Visible: true}))
	calls := pass(t, l, drawlist.PassSurfaces).Calls
	require.Len(t, calls, 2)
	require.Equal(t, red, calls[0].Uniforms.Color)
	require.Equal(t, drawlist.SolidColor, calls[1].Uniforms.Color)
}

// TestContrastColor catches edge lines that vanish into the background: dark
// backgrounds get light lines and light ones dark lines.
func TestContrastColor(t *testing.T) {
	require.Equal(t, lightGrey, drawlist.ContrastColor([4]float32{0, 0, 0, 1}))
	require.Equal(t, drawlist.EdgeColor, drawlist.ContrastColor([4]float32{1, 1, 1, 1}))
	require.Equal(t, lightGrey, drawlist.ContrastColor(drawlist.ClearColor))
}
