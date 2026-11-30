package drawlist

import (
	"encoding/binary"
	"math"
	"slices"

	"github.com/lestrrat-3d/decad-viewer/internal/meshprep"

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

// MaxSections is the most clip planes a draw list carries.
const MaxSections = 6

// setClips sets the call's clip planes, converted to the mesh coordinates of an
// item whose origin is origin. Planes beyond MaxSections are ignored and unused
// entries are zero.
func (u *Uniforms) setClips(planes []Section, origin r3.Vec) {
	u.Clip = [4]float32{0, 0, 0, 0}
	u.ClipMore = [MaxSections - 1][4]float32{}
	for i, p := range planes[:min(len(planes), MaxSections)] {
		if i == 0 {
			u.Clip = p.clipUniform(origin)
			continue
		}
		u.ClipMore[i-1] = p.clipUniform(origin)
	}
}

// without returns the planes but the one at index i.
func without(planes []Section, i int) []Section {
	out := make([]Section, 0, len(planes)-1)
	out = append(out, planes[:i]...)
	return append(out, planes[i+1:]...)
}

// capSet holds the cap quads built for one list of planes, one per plane and
// item.
type capSet struct {
	sections []Section
	offsets  []r3.Vec
	// quads[plane][item]
	quads [][]Buffer
}

// capQuads returns the cap quad buffers for the planes, building them when the
// planes or offsets differ from the last ones built. Each quad is two triangles,
// six vertices of three floats, in the item's mesh coordinates: a square in the
// plane, centred on the body's bounding sphere projected onto it, with sides
// of the sphere's diameter, so it covers any cross-section of the body. An
// item a plane misses has an empty buffer for that plane.
//
// offsets displaces item i by offsets[i]. The quad is built for the plane as the
// item sees it before the displacement, in the item's own frame, so drawing it
// with the displaced model matrix puts it in the world plane. Planes and
// offsets are both part of the cache key.
func (b *Builder) capQuads(world []Section, offsets []r3.Vec) [][]Buffer {
	if cur := b.caps.Load(); cur != nil && slices.Equal(cur.sections, world) && slices.Equal(cur.offsets, offsets) {
		return cur.quads
	}
	set := &capSet{sections: slices.Clone(world), offsets: slices.Clone(offsets), quads: make([][]Buffer, len(world))}
	for pi, plane := range world {
		set.quads[pi] = make([]Buffer, len(b.items))
		for i, item := range b.items {
			if item.Mesh == nil || item.Sheet {
				continue
			}
			sec := plane
			if i < len(offsets) {
				sec.D -= plane.Normal.Dot(offsets[i])
			}
			set.quads[pi][i] = capQuad(item.Mesh, sec)
		}
	}
	b.caps.Store(set)
	return set.quads
}

// capQuad returns the cap quad of mesh m for the plane sec in the mesh's own
// frame, or an empty buffer when the plane misses the mesh's bounding box.
func capQuad(m *meshprep.Mesh, sec Section) Buffer {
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
		return Buffer{Target: ArrayBuffer, Data: nil}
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
	return Buffer{Target: ArrayBuffer, Data: data}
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

// resetCall draws the cap quad as a colourless, depth-free draw that zeroes the
// stencil value wherever it is not zero.
func resetCall(item, vertexBuffer int) Call {
	c := capCall(item, vertexBuffer)
	c.State.DepthTest = false
	c.State.PolygonOffset = false
	c.State.Stencil = StencilReset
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
