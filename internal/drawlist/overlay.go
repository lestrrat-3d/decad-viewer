package drawlist

import (
	"encoding/binary"
	"math"
)

// Overlay is a highlight drawn over one item: some of its triangles tinted, or
// some of its feature edges drawn thick. It is built once with the Builder's
// NewTriangleOverlay or NewLineOverlay and passed to Build every frame, so its
// buffers are uploaded once.
type Overlay struct {
	call Call
	// vertexBuffer is the builder's vertex buffer the call reads, or -1 when
	// the overlay brings its own in vertices.
	vertexBuffer int
	vertices     Buffer
	indices      Buffer
}

// thickStride is position, the other end and the side sign, as floats.
const thickStride = 7 * float32Size

// NewTriangleOverlay returns an overlay that tints the given triangles of item
// i, numbered as in the mesh's Indices, with colour, blended at its alpha. It
// returns nil for an item without triangles or an empty list. Triangle numbers
// outside the mesh are skipped.
func (b *Builder) NewTriangleOverlay(item int, triangles []int, colour [4]float32) *Overlay {
	if item < 0 || item >= len(b.items) || b.vertexBuffer[item] < 0 || len(triangles) == 0 {
		return nil
	}
	mesh := b.items[item].Mesh
	idx := make([]byte, 0, 12*len(triangles))
	n := 0
	for _, t := range triangles {
		if t < 0 || 3*t+3 > len(mesh.Indices) {
			continue
		}
		for _, v := range mesh.Indices[3*t : 3*t+3] {
			idx = binary.LittleEndian.AppendUint32(idx, v)
		}
		n += 3
	}
	if n == 0 {
		return nil
	}
	o := new(Overlay)
	o.vertexBuffer = b.vertexBuffer[item]
	o.indices = Buffer{Target: ElementArrayBuffer, Data: idx}
	c := &o.call
	c.State = State{
		Program: ProgramLine, CullBack: false, TwoSided: false, DepthTest: true,
		PolygonOffset: true, OffsetFactor: -1, OffsetUnits: -1, Overlay: true, CullFront: false, Stencil: StencilNone,
	}
	c.Mode = Triangles
	c.Item = item
	c.PositionOffset, c.NormalOffset, c.Stride = 0, 3*float32Size, surfaceStride
	c.OtherOffset, c.SideOffset = -1, -1
	c.IndexBuffer = -1
	c.Count = n
	c.Uniforms.Color = colour
	c.Uniforms.BackColor = colour
	return o
}

// NewLineOverlay returns an overlay that draws the given feature edge segments
// of item i, numbered as in the mesh's EdgeSegments, as lines HighlightWidthPx
// wide in colour. It returns nil for an item without edges or an empty list.
// Segment numbers outside the mesh are skipped.
func (b *Builder) NewLineOverlay(item int, segments []int, colour [4]float32) *Overlay {
	if item < 0 || item >= len(b.items) || b.items[item].Mesh == nil || len(segments) == 0 {
		return nil
	}
	seg := b.items[item].Mesh.EdgeSegments
	data := make([]byte, 0, 6*thickStride*len(segments))
	n := 0
	put := func(p, other []float32, side float32) {
		for _, v := range p[:3] {
			data = binary.LittleEndian.AppendUint32(data, math.Float32bits(v))
		}
		for _, v := range other[:3] {
			data = binary.LittleEndian.AppendUint32(data, math.Float32bits(v))
		}
		data = binary.LittleEndian.AppendUint32(data, math.Float32bits(side))
		n++
	}
	for _, k := range segments {
		if k < 0 || 6*k+6 > len(seg) {
			continue
		}
		a, c := seg[6*k:6*k+3], seg[6*k+3:6*k+6]
		// Two triangles A+ A- B+ and B+ A- B-. A vertex at B sees the segment
		// the other way round, so its side sign is negated.
		put(a, c, 1)
		put(a, c, -1)
		put(c, a, -1)
		put(c, a, -1)
		put(a, c, -1)
		put(c, a, 1)
	}
	if n == 0 {
		return nil
	}
	o := new(Overlay)
	o.vertexBuffer = -1
	o.vertices = Buffer{Target: ArrayBuffer, Data: data}
	c := &o.call
	c.State = State{
		Program: ProgramThickLine, CullBack: false, TwoSided: false, DepthTest: true,
		PolygonOffset: false, OffsetFactor: 0, OffsetUnits: 0, Overlay: true, CullFront: false, Stencil: StencilNone,
	}
	c.Mode = TriangleList
	c.Item = item
	c.PositionOffset, c.NormalOffset, c.Stride = 0, -1, thickStride
	c.OtherOffset, c.SideOffset = 3*float32Size, 6*float32Size
	c.IndexBuffer = -1
	c.Count = n
	c.Uniforms.Color = colour
	c.Uniforms.BackColor = colour
	c.Uniforms.Width = HighlightWidthPx
	return o
}
