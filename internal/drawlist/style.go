package drawlist

import (
	"encoding/binary"
	"math"
	"slices"
	"sync"

	"github.com/lestrrat-3d/r3"
)

// DisplayMode is how bodies are drawn.
type DisplayMode uint8

const (
	// DisplayShadedEdges draws shaded surfaces and their feature edges.
	DisplayShadedEdges DisplayMode = iota
	// DisplayShaded draws shaded surfaces only.
	DisplayShaded
	// DisplayWireframe draws every triangle edge in the body colour, with no
	// surfaces and no hidden-line removal.
	DisplayWireframe
	// DisplayHiddenLine draws the surfaces in the background colour, which
	// hides what lies behind them, and the feature edges on top in a colour
	// that contrasts with the background.
	DisplayHiddenLine
	numDisplayModes
)

// NumDisplayModes is the number of display modes.
const NumDisplayModes = int(numDisplayModes)

// ItemStyle is the appearance of one item.
type ItemStyle struct {
	// Color is the base colour of the item's surfaces, and of its lines in
	// wireframe.
	Color [4]float32
	// Visible is false to hide the item.
	Visible bool
}

// Style is the appearance of a whole draw list.
type Style struct {
	Display DisplayMode
	// Background is the clear colour.
	Background [4]float32
	// Items styles item i at Items[i]; an item beyond the slice has the default
	// style.
	Items []ItemStyle
	// Section is the clip plane, or nil for none. With a section, solids draw
	// two-sided with half-strength insides and get a flat cap in CapColor
	// where the plane cuts them; sheets are only clipped.
	Section *Section
	// ExtraSections are further clip planes kept together with Section: the
	// kept part is the intersection of every plane's kept side. At most
	// MaxSections planes count in all; the rest are ignored.
	ExtraSections []Section
	// Offsets is the displacement of item i from its placement, in world mm, at
	// Offsets[i]; an item beyond the slice has none. It moves the item's model
	// matrix, its overlays and its cap, and the Section stays a plane in world
	// space. No buffer changes.
	Offsets []r3.Vec
}

// planes returns every clip plane: Section, then ExtraSections, at most
// MaxSections of them.
func (s Style) planes() []Section {
	var out []Section
	if s.Section != nil {
		out = append(out, *s.Section)
	}
	out = append(out, s.ExtraSections...)
	return out[:min(len(out), MaxSections)]
}

// offset returns the displacement of item i.
func (s Style) offset(i int) r3.Vec {
	if i >= 0 && i < len(s.Offsets) {
		return s.Offsets[i]
	}
	return r3.Vec{X: 0, Y: 0, Z: 0}
}

// DefaultItemStyle is the style of an item the Style does not mention.
func DefaultItemStyle() ItemStyle { return ItemStyle{Color: SolidColor, Visible: true} }

// DefaultStyle is shaded with edges on the default background.
func DefaultStyle() Style {
	return Style{Display: DisplayShadedEdges, Background: ClearColor, Items: nil, Section: nil, ExtraSections: nil, Offsets: nil}
}

func (s Style) item(i int) ItemStyle {
	if i >= 0 && i < len(s.Items) {
		return s.Items[i]
	}
	return DefaultItemStyle()
}

// ContrastColor returns the line colour that stands out against bg: dark on a
// light background, light on a dark one. Its channels are multiples of 1/8.
func ContrastColor(bg [4]float32) [4]float32 {
	lum := 0.2126*float64(bg[0]) + 0.7152*float64(bg[1]) + 0.0722*float64(bg[2])
	if lum > 0.5 {
		return [4]float32{0.125, 0.125, 0.125, 1}
	}
	return [4]float32{0.875, 0.875, 0.875, 1}
}

// flatSurface turns a surface call into a flat-colour one, which the shader of
// the line program draws; the polygon offset stays.
func flatSurface(c Call) Call {
	c.State.Program = ProgramLine
	c.State.TwoSided = false
	c.State.CullBack = false
	return c
}

// wire is one item's triangle edges as line segments, built once.
type wire struct {
	once  sync.Once
	buf   Buffer
	count int
}

// wireBuffer returns the line buffer of item i's distinct triangle edges and
// its vertex count. The buffer is built on first use and shared afterwards.
func (b *Builder) wireBuffer(i int) (Buffer, int) {
	w := b.wires[i]
	w.once.Do(func() {
		mesh := b.items[i].Mesh
		if mesh == nil {
			return
		}
		keys := make([]uint64, 0, len(mesh.Indices))
		for t := 0; t+3 <= len(mesh.Indices); t += 3 {
			for k := range 3 {
				u, v := mesh.Indices[t+k], mesh.Indices[t+(k+1)%3]
				keys = append(keys, uint64(min(u, v))<<32|uint64(max(u, v)))
			}
		}
		slices.Sort(keys)
		keys = slices.Compact(keys)
		data := make([]byte, 0, len(keys)*2*lineStride)
		for _, key := range keys {
			for _, v := range [2]uint32{uint32(key >> 32), uint32(key)} {
				for _, f := range mesh.Positions[3*v : 3*v+3] {
					data = binary.LittleEndian.AppendUint32(data, math.Float32bits(f))
				}
			}
		}
		w.buf = Buffer{Target: ArrayBuffer, Data: data}
		w.count = 2 * len(keys)
	})
	return w.buf, w.count
}

// wireCall is the call that draws a wire buffer: lines with no depth test, so
// the far side shows through.
func wireCall(item, vertexBuffer, count int) Call {
	var c Call
	c.State = State{
		Program: ProgramLine, CullBack: false, TwoSided: false, DepthTest: false,
		PolygonOffset: false, OffsetFactor: 0, OffsetUnits: 0, Overlay: false, CullFront: false, Stencil: StencilNone,
	}
	c.Mode = Lines
	c.Item = item
	c.VertexBuffer = vertexBuffer
	c.PositionOffset, c.NormalOffset, c.Stride = 0, -1, lineStride
	c.OtherOffset, c.SideOffset = -1, -1
	c.IndexBuffer = -1
	c.Count = count
	return c
}
