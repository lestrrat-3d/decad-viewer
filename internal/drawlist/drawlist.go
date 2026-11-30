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

	"github.com/lestrrat-3d/decad-viewer/internal/meshprep"
	"github.com/lestrrat-3d/decad-viewer/internal/scene"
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
)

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
	// ProgramLine draws flat-coloured lines.
	ProgramLine
)

// Mode is the primitive type.
type Mode uint8

const (
	// Triangles draws indexed triangles.
	Triangles Mode = iota
	// Lines draws non-indexed line segments, two vertices each.
	Lines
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
}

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
	// normals: NormalOffset is -1.
	PositionOffset, NormalOffset, Stride int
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
}

// NewBuilder lays out the buffers and calls for items. Items with a nil Mesh
// are skipped.
func NewBuilder(items []Item) *Builder {
	b := &Builder{buffers: nil, surfaces: nil, edges: nil, items: slices.Clone(items)}
	for i, item := range items {
		if item.Mesh == nil {
			continue
		}
		if len(item.Mesh.Indices) > 0 {
			vb := len(b.buffers)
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
// viewport vp.
func (b *Builder) Build(cam scene.Camera, vp scene.Viewport) DrawList {
	viewProj := cam.ViewProj(vp.Aspect())
	view := cam.View()
	fill := func(calls []Call) []Call {
		out := slices.Clone(calls)
		for i := range out {
			model := scene.Translation(b.items[out[i].Item].Mesh.Origin)
			out[i].Uniforms = uniforms(viewProj.Mul(model), view.Mul(model), out[i].Uniforms)
		}
		return out
	}
	return DrawList{
		ClearColor: ClearColor,
		Buffers:    b.buffers,
		Passes: []Pass{
			{Name: PassSurfaces, Calls: fill(b.surfaces)},
			{Name: PassEdges, Calls: fill(b.edges)},
		},
	}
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
		PolygonOffset: true, OffsetFactor: offsetFactor, OffsetUnits: offsetUnits,
	}
	c.Mode = Triangles
	c.Item = index
	c.VertexBuffer = vertexBuffer
	c.PositionOffset, c.NormalOffset, c.Stride = 0, 3*float32Size, surfaceStride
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
		PolygonOffset: false, OffsetFactor: 0, OffsetUnits: 0,
	}
	c.Mode = Lines
	c.Item = index
	c.VertexBuffer = vertexBuffer
	c.PositionOffset, c.NormalOffset, c.Stride = 0, -1, lineStride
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
