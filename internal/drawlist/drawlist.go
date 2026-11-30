// Package drawlist is layer L4: it turns a camera and prepared meshes into a
// backend-neutral draw list. The list is a plain Go value with exported
// fields: buffers of little-endian bytes, and draw calls that carry their own
// pipeline state and uniforms. Building it twice from the same input gives the
// same value. The package imports no syscall/js.
package drawlist

import (
	"encoding/binary"
	"math"
	"slices"
	"sync/atomic"

	"github.com/lestrrat-3d/decad-viewer/internal/meshprep"
	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/r3"
)

// Shading model, evaluated by the surface shader:
//
//	colour = base.rgb * (Ambient + Diffuse * max(dot(n, LightDir), 0))
//
// where n is the unit normal in view space. A sheet seen from behind uses the
// flipped normal and BackColor.
const (
	// Ambient is the unlit fraction of the base colour.
	Ambient = 0.25
	// Diffuse is the fraction of the base colour a face turned straight at the
	// light receives on top of Ambient.
	Diffuse = 0.75
)

// Colours are RGBA in [0, 1]. Each channel is a multiple of 1/8 so the 8-bit
// result of the shading model is easy to compute by hand.
var (
	// ClearColor fills the framebuffer: (16, 32, 64) in 8-bit.
	ClearColor = [4]float32{16.0 / 255, 32.0 / 255, 64.0 / 255, 1}
	// SolidColor is the base colour of solids and of a sheet's front side.
	SolidColor = [4]float32{0.625, 0.75, 0.875, 1}
	// SheetBackColor is the base colour of a sheet's back side.
	SheetBackColor = [4]float32{0.875, 0.5, 0.25, 1}
	// EdgeColor is the colour of feature edge lines.
	EdgeColor = [4]float32{0.125, 0.125, 0.125, 1}
	// SelectColor tints selected faces and bodies and colours selected edges.
	// A face or body overlay blends it at its alpha over the shaded surface.
	SelectColor = [4]float32{1, 0.75, 0.25, 0.5}
	// HoverColor is SelectColor's counterpart for the item under the cursor.
	HoverColor = [4]float32{0.5, 1, 1, 0.25}
)

// HighlightWidthPx is the width in pixels of a highlighted edge.
const HighlightWidthPx = 4

// LightDir is the unit direction from the surface toward the light, in view
// space: up, right and toward the viewer.
var LightDir = [3]float32{
	float32(1 / math.Sqrt(6)), float32(1 / math.Sqrt(6)), float32(2 / math.Sqrt(6)),
}

// Polygon offset applied to surfaces so edge lines drawn at the same depth
// win the depth test.
const (
	offsetFactor = 1
	offsetUnits  = 1
)

// Item is one body to draw.
type Item struct {
	// Mesh is the prepared mesh.
	Mesh *meshprep.Mesh
	// Sheet reports a sheet: drawn two-sided with no back-face culling.
	Sheet bool
}

// BufferTarget is the kind of GPU buffer.
type BufferTarget uint8

const (
	// ArrayBuffer holds vertex attributes.
	ArrayBuffer BufferTarget = iota
	// ElementArrayBuffer holds uint32 indices.
	ElementArrayBuffer
)

// Buffer is a block of bytes to upload.
type Buffer struct {
	Target BufferTarget
	// Data is little-endian, a whole number of 4-byte elements.
	Data []byte
}

// Program selects the shader pair.
type Program uint8

const (
	// ProgramSurface shades triangles with the model above.
	ProgramSurface Program = iota
	// ProgramLine draws flat-coloured lines, or flat-coloured triangles.
	ProgramLine
	// ProgramThickLine draws line segments of a width in pixels as quads.
	ProgramThickLine
)

// Mode is the primitive type.
type Mode uint8

const (
	// Triangles draws indexed triangles.
	Triangles Mode = iota
	// Lines draws non-indexed line segments, two vertices each.
	Lines
	// TriangleList draws non-indexed triangles, three vertices each.
	TriangleList
)

// State is the pipeline state of one draw call.
type State struct {
	Program Program
	// CullBack discards back-facing triangles.
	CullBack bool
	// TwoSided shades back faces with the flipped normal and BackColor.
	TwoSided bool
	// DepthTest enables the depth test.
	DepthTest bool
	// PolygonOffset enables polygon offset with OffsetFactor and OffsetUnits.
	PolygonOffset bool
	OffsetFactor  float32
	OffsetUnits   float32
	// Overlay blends the call's colour over what is drawn, tests depth with
	// less-or-equal and does not write depth.
	Overlay bool
	// CullFront discards front-facing triangles. It is for the stencil
	// counting of section caps.
	CullFront bool
	// Stencil selects the stencil behaviour of a section cap call.
	Stencil StencilMode
}

// StencilMode is how a call uses the stencil buffer.
type StencilMode uint8

const (
	// StencilNone leaves the stencil buffer alone.
	StencilNone StencilMode = iota
	// StencilCountBack adds one for every back-facing fragment and draws no
	// colour and no depth.
	StencilCountBack
	// StencilCountFront subtracts one for every front-facing fragment and
	// draws no colour and no depth.
	StencilCountFront
	// StencilCap draws only where the stencil value is not zero, and resets
	// the stencil value to zero there.
	StencilCap
	// StencilReset draws no colour and no depth and sets the stencil value to
	// zero wherever it is not zero. It clears what a cap that clipped fragments
	// away left behind, so the next section plane counts from zero.
	StencilReset
)

// Uniforms are the per-call shader inputs.
type Uniforms struct {
	// MVP is projection * view * model, column-major; the translation sits at
	// elements 12 to 14.
	MVP [16]float32
	// Normal is the upper-left 3x3 of the model-view matrix, column-major. The
	// model-view matrix has no scale, so it also rotates normals.
	Normal [9]float32
	// Light is LightDir.
	Light [3]float32
	// Color is the base colour: the body colour, or the edge colour.
	Color [4]float32
	// BackColor is the base colour of back faces when State.TwoSided is set.
	BackColor [4]float32
	// Ambient and Diffuse are the shading model's factors.
	Ambient, Diffuse float32
	// Viewport is the framebuffer size in pixels and Width the line width in
	// pixels; only ProgramThickLine reads them.
	Viewport [2]float32
	Width    float32
	// Clip is the clip plane in the call's mesh coordinates: a fragment at
	// position p is discarded when dot(Clip[0:3], p) is less than Clip[3]. The
	// zero value discards nothing.
	Clip [4]float32
	// ClipMore are the planes after Clip, in the same form, when the call is
	// clipped by several planes; a fragment is discarded when it is on the cut
	// side of any. Unused entries are zero and discard nothing.
	ClipMore [MaxSections - 1][4]float32
}

// Call is one draw.
type Call struct {
	State State
	Mode  Mode
	// Item is the index of the Item the call draws.
	Item int
	// VertexBuffer indexes DrawList.Buffers.
	VertexBuffer int
	// PositionOffset, NormalOffset and Stride are in bytes. A line call has no
	// normals: NormalOffset is -1. OtherOffset and SideOffset locate the other
	// end of the segment and the side sign of a thick line vertex, and are -1
	// for every other call.
	PositionOffset, NormalOffset, Stride int
	OtherOffset, SideOffset              int
	// IndexBuffer indexes DrawList.Buffers, or is -1 for a non-indexed draw.
	IndexBuffer int
	// IndexOffset is in bytes.
	IndexOffset int
	// Count is the number of indices, or of vertices when non-indexed.
	Count    int
	Uniforms Uniforms
}

// Pass is an ordered group of calls.
type Pass struct {
	Name  string
	Calls []Call
}

// DrawList is everything a backend needs to draw one frame.
type DrawList struct {
	ClearColor [4]float32
	Buffers    []Buffer
	// Passes run in order: surfaces first, then edges.
	Passes []Pass
}

// Pass names.
const (
	PassSurfaces = "surfaces"
	PassEdges    = "edges"
	// PassOverlays holds highlights, drawn after the edges.
	PassOverlays = "overlays"
)

const (
	float32Size = 4
	// surfaceStride is position (3 floats) then normal (3 floats).
	surfaceStride = 6 * float32Size
	lineStride    = 3 * float32Size
)

// Builder holds the buffers and call layout of a fixed set of items, so each
// frame only recomputes the uniforms. The buffers are built once; every
// DrawList it returns shares them, which lets a backend recognise an unchanged
// buffer by its address. A Builder is immutable and safe for concurrent use.
type Builder struct {
	buffers []Buffer
	// surfaces and edges are the calls with their uniforms' colours set and
	// their matrices zero.
	surfaces, edges []Call
	items           []Item
	// vertexBuffer is the index in buffers of each item's surface vertex
	// buffer, or -1 for an item without triangles.
	vertexBuffer []int
	// wires holds each item's triangle edge lines, built on first use.
	wires []*wire
	// caps holds the cap quads of the last section plane.
	caps atomic.Pointer[capSet]
}

// NewBuilder lays out the buffers and calls for items. Items with a nil Mesh
// are skipped.
func NewBuilder(items []Item) *Builder {
	b := &Builder{
		buffers: nil, surfaces: nil, edges: nil, items: slices.Clone(items), vertexBuffer: make([]int, len(items)),
		wires: make([]*wire, len(items)), caps: atomic.Pointer[capSet]{},
	}
	for i := range b.wires {
		b.wires[i] = new(wire)
	}
	for i, item := range items {
		b.vertexBuffer[i] = -1
		if item.Mesh == nil {
			continue
		}
		if len(item.Mesh.Indices) > 0 {
			vb := len(b.buffers)
			b.vertexBuffer[i] = vb
			b.buffers = append(b.buffers,
				Buffer{Target: ArrayBuffer, Data: interleave(item.Mesh.Positions, item.Mesh.Normals)},
				Buffer{Target: ElementArrayBuffer, Data: indexBytes(item.Mesh.Indices)})
			b.surfaces = append(b.surfaces, surfaceCall(item, i, vb))
		}
		if len(item.Mesh.EdgeSegments) > 0 {
			eb := len(b.buffers)
			b.buffers = append(b.buffers, Buffer{Target: ArrayBuffer, Data: floatBytes(item.Mesh.EdgeSegments)})
			b.edges = append(b.edges, edgeCall(item, i, eb))
		}
	}
	return b
}

// Build returns the draw list for the builder's items seen through cam on a
// viewport vp, in the default style: shaded with edges, every item visible in
// its default colour, on the default background.
func (b *Builder) Build(cam scene.Camera, vp scene.Viewport, overlays ...*Overlay) DrawList {
	return b.BuildStyled(cam, vp, DefaultStyle(), overlays...)
}

// BuildStyled is Build with a style: the display mode, the background, and a
// colour and visibility per item. An item beyond style.Items has the default
// item style. Hidden items add no calls.
func (b *Builder) BuildStyled(cam scene.Camera, vp scene.Viewport, style Style, overlays ...*Overlay) DrawList {
	viewProj := cam.ViewProj(vp.Aspect())
	view := cam.View()
	edgeColor := EdgeColor
	if style.Display == DisplayHiddenLine {
		edgeColor = ContrastColor(style.Background)
	}
	list := DrawList{
		ClearColor: style.Background,
		Buffers:    b.buffers,
		Passes: []Pass{
			{Name: PassSurfaces, Calls: nil},
			{Name: PassEdges, Calls: nil},
			{Name: PassOverlays, Calls: nil},
		},
	}
	planes := style.planes()
	var emitAt func(pass int, c Call, color [4]float32, origin r3.Vec, clips []Section)
	grow := func() { list.Buffers = slices.Clone(b.buffers) }
	appended := false
	emit := func(pass int, c Call, color [4]float32) {
		emitAt(pass, c, color, b.items[c.Item].Mesh.Origin.Add(style.offset(c.Item)), planes)
	}
	emitAt = func(pass int, c Call, color [4]float32, origin r3.Vec, clips []Section) {
		model := scene.Translation(origin)
		c.Uniforms = uniforms(viewProj.Mul(model), view.Mul(model), c.Uniforms)
		c.Uniforms.Viewport = [2]float32{float32(vp.Width), float32(vp.Height)}
		c.Uniforms.Color = color
		c.Uniforms.setClips(clips, origin)
		list.Passes[pass].Calls = append(list.Passes[pass].Calls, c)
	}
	for _, c := range b.surfaces {
		is := style.item(c.Item)
		if !is.Visible {
			continue
		}
		switch style.Display {
		case DisplayShaded, DisplayShadedEdges:
			if len(planes) > 0 && !b.items[c.Item].Sheet {
				c.State.CullBack, c.State.TwoSided = false, true
				c.Uniforms.BackColor = interiorColor(is.Color)
			}
			emit(0, c, is.Color)
		case DisplayHiddenLine:
			flat := flatSurface(c)
			emit(0, flat, style.Background)
		case DisplayWireframe:
		}
	}
	if len(planes) > 0 && style.Display != DisplayWireframe {
		quads := b.capQuads(planes, style.Offsets)
		for _, c := range b.surfaces {
			if !style.item(c.Item).Visible || b.items[c.Item].Sheet {
				continue
			}
			origin := b.items[c.Item].Mesh.Origin.Add(style.offset(c.Item))
			for pi := range planes {
				if len(quads[pi][c.Item].Data) == 0 {
					continue
				}
				if !appended {
					grow()
					appended = true
				}
				quad := len(list.Buffers)
				list.Buffers = append(list.Buffers, quads[pi][c.Item])
				// Whether a point of plane pi is inside the solid does not depend
				// on the other planes, so the count is clipped by pi alone. The
				// other planes clip the cap, where they cut the cross-section.
				emitAt(0, countCall(c, StencilCountBack), c.Uniforms.Color, origin, planes[pi:pi+1])
				emitAt(0, countCall(c, StencilCountFront), c.Uniforms.Color, origin, planes[pi:pi+1])
				emitAt(0, capCall(c.Item, quad), CapColor, origin, without(planes, pi))
				if len(planes) > 1 {
					// A cap fragment the other planes discard leaves its count
					// behind; clear it so the next plane starts from zero.
					emitAt(0, resetCall(c.Item, quad), CapColor, origin, nil)
				}
			}
		}
	}
	for _, c := range b.edges {
		if !style.item(c.Item).Visible {
			continue
		}
		if style.Display == DisplayShadedEdges || style.Display == DisplayHiddenLine {
			emit(1, c, edgeColor)
		}
	}
	if style.Display == DisplayWireframe {
		for i := range b.items {
			if !style.item(i).Visible {
				continue
			}
			buf, count := b.wireBuffer(i)
			if count == 0 {
				continue
			}
			if !appended {
				grow()
				appended = true
			}
			c := wireCall(i, len(list.Buffers), count)
			list.Buffers = append(list.Buffers, buf)
			emit(1, c, style.item(i).Color)
		}
	}
	if len(overlays) > 0 && !appended {
		grow()
	}
	for _, o := range overlays {
		if o.call.Item >= 0 && !style.item(o.call.Item).Visible {
			continue
		}
		c := o.call
		c.VertexBuffer = o.vertexBuffer
		if c.VertexBuffer < 0 {
			c.VertexBuffer = len(list.Buffers)
			list.Buffers = append(list.Buffers, o.vertices)
		}
		if o.indices.Data != nil {
			c.IndexBuffer = len(list.Buffers)
			list.Buffers = append(list.Buffers, o.indices)
		}
		origin := o.origin
		if c.Item >= 0 {
			origin = b.items[c.Item].Mesh.Origin.Add(style.offset(c.Item))
		}
		clips := planes
		if o.own != nil {
			clips = slices.DeleteFunc(slices.Clone(planes), o.onPlane)
		}
		emitAt(2, c, c.Uniforms.Color, origin, clips)
	}
	return list
}

// Build returns the draw list for items seen through cam on a viewport vp. It
// is NewBuilder(items).Build(cam, vp).
func Build(cam scene.Camera, vp scene.Viewport, items []Item) DrawList {
	return NewBuilder(items).Build(cam, vp)
}

func surfaceCall(item Item, index, vertexBuffer int) Call {
	var c Call
	c.State = State{
		Program: ProgramSurface, CullBack: !item.Sheet, TwoSided: item.Sheet, DepthTest: true,
		PolygonOffset: true, OffsetFactor: offsetFactor, OffsetUnits: offsetUnits, Overlay: false, CullFront: false, Stencil: StencilNone,
	}
	c.Mode = Triangles
	c.Item = index
	c.VertexBuffer = vertexBuffer
	c.PositionOffset, c.NormalOffset, c.Stride = 0, 3*float32Size, surfaceStride
	c.OtherOffset, c.SideOffset = -1, -1
	c.IndexBuffer = vertexBuffer + 1
	c.IndexOffset = 0
	c.Count = len(item.Mesh.Indices)
	c.Uniforms.Color = SolidColor
	c.Uniforms.BackColor = SheetBackColor
	return c
}

func edgeCall(item Item, index, vertexBuffer int) Call {
	var c Call
	c.State = State{
		Program: ProgramLine, CullBack: false, TwoSided: false, DepthTest: true,
		PolygonOffset: false, OffsetFactor: 0, OffsetUnits: 0, Overlay: false, CullFront: false, Stencil: StencilNone,
	}
	c.Mode = Lines
	c.Item = index
	c.VertexBuffer = vertexBuffer
	c.PositionOffset, c.NormalOffset, c.Stride = 0, -1, lineStride
	c.OtherOffset, c.SideOffset = -1, -1
	c.IndexBuffer = -1
	c.IndexOffset = 0
	c.Count = len(item.Mesh.EdgeSegments) / 3
	c.Uniforms.Color = EdgeColor
	c.Uniforms.BackColor = EdgeColor
	return c
}

// uniforms converts the float64 matrices to the float32 values the shaders
// read. Both products are formed in float64 first.
func uniforms(mvp, modelView scene.Mat4, u Uniforms) Uniforms {
	for i, v := range mvp {
		u.MVP[i] = float32(v)
	}
	for col := range 3 {
		for row := range 3 {
			u.Normal[col*3+row] = float32(modelView[col*4+row])
		}
	}
	u.Light = LightDir
	u.Ambient, u.Diffuse = Ambient, Diffuse
	return u
}

func floatBytes(f []float32) []byte {
	out := make([]byte, 0, len(f)*float32Size)
	for _, v := range f {
		out = binary.LittleEndian.AppendUint32(out, math.Float32bits(v))
	}
	return out
}

// interleave returns position and normal triples alternating per vertex.
func interleave(positions, normals []float32) []byte {
	out := make([]byte, 0, (len(positions)+len(normals))*float32Size)
	for i := 0; i+3 <= len(positions); i += 3 {
		for _, v := range positions[i : i+3] {
			out = binary.LittleEndian.AppendUint32(out, math.Float32bits(v))
		}
		for _, v := range normals[i : i+3] {
			out = binary.LittleEndian.AppendUint32(out, math.Float32bits(v))
		}
	}
	return out
}

func indexBytes(idx []uint32) []byte {
	out := make([]byte, 0, len(idx)*4)
	for _, v := range idx {
		out = binary.LittleEndian.AppendUint32(out, v)
	}
	return out
}
