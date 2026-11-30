package drawlist

import (
	"encoding/binary"
	"math"
	"slices"

	"github.com/lestrrat-3d/r3"
)

// CapColor is the flat colour of the cut surface of a sectioned solid.
var CapColor = [4]float32{0.875, 0.375, 0.25, 1}

// Section is a clip plane. The part of every item where dot(Normal, p) is at
// least D, in world mm, stays; the rest is cut away. Normal must be a unit
// vector.
type Section struct {
	Normal r3.Vec
	D      float64
}

// interiorColor is the base colour of the inside faces of a sectioned solid:
// the body colour at half strength.
func interiorColor(c [4]float32) [4]float32 {
	return [4]float32{c[0] / 2, c[1] / 2, c[2] / 2, c[3]}
}

// clipUniform converts the plane to the mesh coordinates of an item whose
// origin is origin: n . (p - origin) is n . p - n . origin.
func (s Section) clipUniform(origin r3.Vec) [4]float32 {
	return [4]float32{
		float32(s.Normal.X), float32(s.Normal.Y), float32(s.Normal.Z), float32(s.D - s.Normal.Dot(origin)),
	}
}

// capSet holds the cap quads built for one plane, one per item.
type capSet struct {
	section Section
	offsets []r3.Vec
	quads   []Buffer
}

// capQuads returns the cap quad buffers for the plane, building them when the
// plane differs from the last one built. Each quad is two triangles, six
// vertices of three floats, in the item's mesh coordinates: a square in the
// plane, centred on the body's bounding sphere projected onto it, with sides
// of the sphere's diameter, so it covers any cross-section of the body. An
// item the plane misses has an empty buffer.
//
// offsets displaces item i by offsets[i]. The quad is built for the plane as the
// item sees it before the displacement, in the item's own frame, so drawing it
// with the displaced model matrix puts it in the world plane. Planes and
// offsets are both part of the cache key.
func (b *Builder) capQuads(world Section, offsets []r3.Vec) []Buffer {
	if cur := b.caps.Load(); cur != nil && cur.section == world && slices.Equal(cur.offsets, offsets) {
		return cur.quads
	}
	set := &capSet{section: world, offsets: slices.Clone(offsets), quads: make([]Buffer, len(b.items))}
	for i, item := range b.items {
		if item.Mesh == nil || item.Sheet {
			continue
		}
		sec := world
		if i < len(offsets) {
			sec.D -= world.Normal.Dot(offsets[i])
		}
		m := item.Mesh
		centre := r3.Vec{X: (m.Min.X + m.Max.X) / 2, Y: (m.Min.Y + m.Max.Y) / 2, Z: (m.Min.Z + m.Max.Z) / 2}
		radius := m.Max.Sub(m.Min).Len() / 2
		dist := sec.Normal.Dot(centre) - sec.D
		// The plane must cross the bounding box, not just its sphere.
		lo, hi := math.Inf(1), math.Inf(-1)
		for _, x := range [2]float64{m.Min.X, m.Max.X} {
			for _, y := range [2]float64{m.Min.Y, m.Max.Y} {
				for _, z := range [2]float64{m.Min.Z, m.Max.Z} {
					d := sec.Normal.Dot(r3.Vec{X: x, Y: y, Z: z}) - sec.D
					lo, hi = min(lo, d), max(hi, d)
				}
			}
		}
		if lo > 0 || hi < 0 {
			continue
		}
		onPlane := centre.Sub(sec.Normal.Scale(dist))
		u, v := planeBasis(sec.Normal)
		var data []byte
		corner := func(su, sv float64) {
			p := onPlane.Add(u.Scale(su * radius)).Add(v.Scale(sv * radius)).Sub(m.Origin)
			for _, c := range [3]float64{p.X, p.Y, p.Z} {
				data = binary.LittleEndian.AppendUint32(data, math.Float32bits(float32(c)))
			}
		}
		for _, c := range [6][2]float64{{-1, -1}, {1, -1}, {1, 1}, {-1, -1}, {1, 1}, {-1, 1}} {
			corner(c[0], c[1])
		}
		set.quads[i] = Buffer{Target: ArrayBuffer, Data: data}
	}
	b.caps.Store(set)
	return set.quads
}

// planeBasis returns two unit vectors that span the plane with unit normal n,
// right-handed with n: u x v = n.
func planeBasis(n r3.Vec) (u, v r3.Vec) {
	axis := r3.Vec{X: 1, Y: 0, Z: 0}
	if math.Abs(n.X) > 0.5 {
		axis = r3.Vec{X: 0, Y: 1, Z: 0}
	}
	u, _ = axis.Cross(n).Normalize()
	v = n.Cross(u)
	return u, v
}

// countCall is a call that adds or subtracts one per fragment of the item's
// triangles in the stencil buffer: the surface call turned into a flat,
// colourless, depth-free draw with the faces it counts.
func countCall(c Call, mode StencilMode) Call {
	c.State.Program = ProgramLine
	c.State.TwoSided = false
	c.State.DepthTest = false
	c.State.PolygonOffset = false
	c.State.Stencil = mode
	c.State.CullBack = mode == StencilCountFront
	c.State.CullFront = mode == StencilCountBack
	return c
}

// capCall draws the cap quad where the stencil is non-zero.
func capCall(item, vertexBuffer int) Call {
	var c Call
	c.State = State{
		Program: ProgramLine, CullBack: false, TwoSided: false, DepthTest: true,
		PolygonOffset: true, OffsetFactor: -1, OffsetUnits: -1, Overlay: false, CullFront: false,
		Stencil: StencilCap,
	}
	c.Mode = TriangleList
	c.Item = item
	c.VertexBuffer = vertexBuffer
	c.PositionOffset, c.NormalOffset, c.Stride = 0, -1, lineStride
	c.OtherOffset, c.SideOffset = -1, -1
	c.IndexBuffer = -1
	c.Count = 6
	return c
}
