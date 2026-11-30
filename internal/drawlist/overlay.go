package drawlist

import (
	"encoding/binary"
	"math"

	"github.com/lestrrat-3d/r3"
)

// Overlay is a highlight drawn over one item: some of its triangles tinted, or
// some of its feature edges drawn thick. It is built once with the Builder's
// NewTriangleOverlay or NewLineOverlay and passed to Build every frame, so its
// buffers are uploaded once.
type Overlay struct {
	call Call
	// origin is the model origin of an overlay that belongs to no item
	// (Call.Item is -1); vertices are relative to it.
	origin r3.Vec
	// vertexBuffer is the builder's vertex buffer the call reads, or -1 when
	// the overlay brings its own in vertices.
	vertexBuffer int
	vertices     Buffer
	indices      Buffer
	// own is the plane an outline lies in, or nil. The overlay is clipped by
	// every other plane but not by this one, which it lies on.
	own *Section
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

// NewSegmentOverlay returns an overlay of world-space line segments of width
// pixels in colour, for markers and dimension lines. It belongs to no item, so
// it is drawn whatever is visible. With onTop set it ignores depth and shows
// through bodies. It returns nil for an empty list or a segment that is not
// finite. The vertices are stored relative to the first point, so a body far
// from the origin keeps its precision.
func NewSegmentOverlay(segments [][2]r3.Vec, colour [4]float32, width float32, onTop bool) *Overlay {
	if len(segments) == 0 {
		return nil
	}
	origin := segments[0][0]
	data := make([]byte, 0, 6*thickStride*len(segments))
	n := 0
	put := func(p, other r3.Vec, side float32) {
		for _, v := range [6]float64{p.X - origin.X, p.Y - origin.Y, p.Z - origin.Z, other.X - origin.X, other.Y - origin.Y, other.Z - origin.Z} {
			data = binary.LittleEndian.AppendUint32(data, math.Float32bits(float32(v)))
		}
		data = binary.LittleEndian.AppendUint32(data, math.Float32bits(side))
		n++
	}
	for _, sg := range segments {
		a, c := sg[0], sg[1]
		if !finiteVec(a) || !finiteVec(c) {
			continue
		}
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
	o.origin = origin
	o.vertexBuffer = -1
	o.vertices = Buffer{Target: ArrayBuffer, Data: data}
	c := &o.call
	c.State = State{
		Program: ProgramThickLine, CullBack: false, TwoSided: false, DepthTest: !onTop,
		PolygonOffset: false, OffsetFactor: 0, OffsetUnits: 0, Overlay: true, CullFront: false, Stencil: StencilNone,
	}
	c.Mode = TriangleList
	c.Item = -1
	c.PositionOffset, c.NormalOffset, c.Stride = 0, -1, thickStride
	c.OtherOffset, c.SideOffset = 3*float32Size, 6*float32Size
	c.IndexBuffer = -1
	c.Count = n
	c.Uniforms.Color = colour
	c.Uniforms.BackColor = colour
	c.Uniforms.Width = width
	return o
}

// SectionOutlineColor is the colour of a section's outline: the cap colour
// mixed three quarters toward white, so it reads on the cap.
var SectionOutlineColor = [4]float32{
	CapColor[0]*0.25 + 0.75, CapColor[1]*0.25 + 0.75, CapColor[2]*0.25 + 0.75, 1,
}

// SectionOutlineWidthPx is the width of a section outline in pixels.
const SectionOutlineWidthPx = 2

// NewOutlineOverlay returns an overlay of the outline segments of a section
// whose plane has the given normal (either sign) and offset D. It is clipped by
// every section plane except that one, and tests depth with a small offset so it
// shows on the cap it lies in. It returns nil for an empty list.
func NewOutlineOverlay(segments [][2]r3.Vec, plane Section) *Overlay {
	o := NewSegmentOverlay(segments, SectionOutlineColor, SectionOutlineWidthPx, false)
	if o == nil {
		return nil
	}
	o.call.State.PolygonOffset = true
	o.call.State.OffsetFactor, o.call.State.OffsetUnits = -2, -2
	own := plane
	o.own = &own
	return o
}

// onPlane reports whether p is the plane the outline lies in, with either
// orientation.
func (o *Overlay) onPlane(p Section) bool {
	if o.own == nil {
		return false
	}
	return (p.Normal == o.own.Normal && p.D == o.own.D) ||
		(p.Normal == o.own.Normal.Scale(-1) && p.D == -o.own.D)
}

func finiteVec(v r3.Vec) bool {
	for _, c := range [3]float64{v.X, v.Y, v.Z} {
		if math.IsNaN(c) || math.IsInf(c, 0) {
			return false
		}
	}
	return true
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
