// Package pick finds what a ray or a pixel meets: the nearest triangle of the
// loaded meshes, and the nearest feature edge to a pixel. It belongs to layer
// L2, scene and picking, and imports only the camera types and the prepared
// meshes. It never recovers from a panic.
package pick

import (
	"math"
	"slices"

	"github.com/lestrrat-3d/decad-viewer/internal/meshprep"
	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/r3"
)

// noHit is the zero Hit returned with a false flag.
var noHit = Hit{Body: 0, Triangle: 0, Face: 0, Back: false, T: 0, Point: r3.Vec{X: 0, Y: 0, Z: 0}}

// Hit is the nearest surface a ray meets.
type Hit struct {
	// Body is the index of the mesh in the Index.
	Body int
	// Triangle is the index of the triangle in the mesh's Indices, three
	// indices per triangle.
	Triangle int
	// Face is the mesh face id of the triangle.
	Face int
	// Back is true when the ray meets the triangle from behind, that is from
	// its inner side for a solid wound counter-clockwise from outside.
	Back bool
	// T is the distance along the ray in mm.
	T float64
	// Point is the hit point in world coordinates.
	Point r3.Vec
}

// Filter says whether body i may be hit. A nil Filter admits every body.
type Filter func(body int) bool

// leafSize is the most triangles a BVH leaf holds.
const leafSize = 4

// Index is a BVH over each body's triangles. It is immutable after NewIndex
// and safe for concurrent use.
type Index struct {
	bodies []*body
	// offsets is the displacement of each body from its mesh placement, or nil
	// for none. See WithOffsets.
	offsets []r3.Vec
}

// WithOffsets returns an index that shares ix's BVHs and places body i at its
// mesh placement plus offsets[i]. Hits, edges and vertices are reported in the
// displaced world coordinates. A body beyond the slice has no offset. The BVHs
// are not rebuilt, so changing the offsets is cheap.
func (ix *Index) WithOffsets(offsets []r3.Vec) *Index {
	return &Index{bodies: ix.bodies, offsets: slices.Clone(offsets)}
}

// offset returns the displacement of body i.
func (ix *Index) offset(i int) r3.Vec {
	if i < len(ix.offsets) {
		return ix.offsets[i]
	}
	return r3.Vec{X: 0, Y: 0, Z: 0}
}

// origin returns the world position of body i's mesh coordinate origin.
func (ix *Index) origin(i int) r3.Vec { return ix.bodies[i].mesh.Origin.Add(ix.offset(i)) }

// body is one mesh with its acceleration structure. Triangles are in mesh
// coordinates: positions relative to the mesh's Origin, in float64.
type body struct {
	mesh *meshprep.Mesh
	// tris holds three float64 vertices per triangle, nine values each.
	tris  []float64
	order []int32
	nodes []node
}

// node is a BVH node. A leaf has count > 0 and covers order[first:first+count];
// an inner node has its children at nodes[left] and nodes[left+1].
type node struct {
	lo, hi [3]float64
	first  int32
	count  int32
	left   int32
}

// emptyNode is a placeholder until build fills the node in.
var emptyNode = node{lo: [3]float64{}, hi: [3]float64{}, first: 0, count: 0, left: 0}

// NewIndex builds the index. A nil mesh is an empty body that is never hit.
func NewIndex(meshes []*meshprep.Mesh) *Index {
	ix := &Index{bodies: make([]*body, len(meshes)), offsets: nil}
	for i, m := range meshes {
		ix.bodies[i] = newBody(m)
	}
	return ix
}

func newBody(m *meshprep.Mesh) *body {
	b := &body{mesh: m, tris: nil, order: nil, nodes: nil}
	if m == nil {
		return b
	}
	n := len(m.Indices) / 3
	b.tris = make([]float64, 9*n)
	for t := range n {
		for k := range 3 {
			v := int(m.Indices[3*t+k])
			for c := range 3 {
				b.tris[9*t+3*k+c] = float64(m.Positions[3*v+c])
			}
		}
	}
	b.order = make([]int32, n)
	for i := range b.order {
		b.order[i] = int32(i)
	}
	if n > 0 {
		b.nodes = append(b.nodes, emptyNode)
		b.build(0, 0, n)
	}
	return b
}

// bounds returns the box of triangles order[first:first+count].
func (b *body) bounds(first, count int) (lo, hi [3]float64) {
	lo = [3]float64{math.Inf(1), math.Inf(1), math.Inf(1)}
	hi = [3]float64{math.Inf(-1), math.Inf(-1), math.Inf(-1)}
	for _, t := range b.order[first : first+count] {
		for k := range 9 {
			c := k % 3
			v := b.tris[9*int(t)+k]
			lo[c], hi[c] = min(lo[c], v), max(hi[c], v)
		}
	}
	return lo, hi
}

// centroid returns the centroid coordinate of triangle t on axis c.
func (b *body) centroid(t int32, c int) float64 {
	o := 9 * int(t)
	return (b.tris[o+c] + b.tris[o+3+c] + b.tris[o+6+c]) / 3
}

// build fills nodes[at] for the triangles order[first:first+count], splitting
// at the median centroid of the longest axis.
func (b *body) build(at, first, count int) {
	lo, hi := b.bounds(first, count)
	b.nodes[at] = node{lo: lo, hi: hi, first: int32(first), count: int32(count), left: 0}
	if count <= leafSize {
		return
	}
	axis := 0
	for c := 1; c < 3; c++ {
		if hi[c]-lo[c] > hi[axis]-lo[axis] {
			axis = c
		}
	}
	part := b.order[first : first+count]
	slices.SortFunc(part, func(x, y int32) int {
		cx, cy := b.centroid(x, axis), b.centroid(y, axis)
		switch {
		case cx < cy:
			return -1
		case cx > cy:
			return 1
		}
		return int(x) - int(y)
	})
	half := count / 2
	left := len(b.nodes)
	b.nodes = append(b.nodes, emptyNode, emptyNode)
	b.nodes[at].count = 0
	b.nodes[at].left = int32(left)
	b.build(left, first, half)
	b.build(left+1, first+half, count-half)
}

// candidate is the best hit so far on one body.
type candidate struct {
	t   float64
	tri int
	ok  bool
}

// better reports whether (t, tri) beats c: nearer, or equal and a lower index.
func (c candidate) better(t float64, tri int) bool {
	return !c.ok || t < c.t || (t == c.t && tri < c.tri)
}

// Ray returns the nearest hit of r at a distance of at least zero, among the
// bodies f admits. Equal distances go to the lower body, then the lower
// triangle. The direction need not be a unit vector; T is measured along it
// as a unit vector. A ray with a non-finite origin or direction, a zero
// direction, or an origin beyond 1e9 mm hits nothing.
func (ix *Index) Ray(r scene.Ray, f Filter) (Hit, bool) {
	return ix.cast(r, f, nil, false)
}

// Clip is a clip plane: points p with dot(Normal, p) >= D are kept, the rest
// are cut away and cannot be hit. Normal is a unit vector.
type Clip struct {
	Normal r3.Vec
	D      float64
}

// Keeps reports whether the point is on the kept side of the plane.
func (c Clip) Keeps(p r3.Vec) bool { return c.Normal.Dot(p) >= c.D }

// Keeper says which points a clip keeps. A nil Keeper keeps everything. Clip
// and ClipSet are Keepers; pass a nil interface, not a nil *Clip, for none.
type Keeper interface {
	Keeps(p r3.Vec) bool
}

// ClipSet is several clip planes at once: a point is kept when every plane keeps
// it. The empty set keeps everything.
type ClipSet []Clip

// Keeps reports whether the point is on the kept side of every plane.
func (cs ClipSet) Keeps(p r3.Vec) bool {
	for _, c := range cs {
		if !c.Keeps(p) {
			return false
		}
	}
	return true
}

// RayClip is Ray against the part of the bodies that clip keeps. A nil clip
// keeps everything. A triangle hit on the cut-away side does not count, and
// the ray goes on to the next surface behind it.
func (ix *Index) RayClip(r scene.Ray, f Filter, clip Keeper) (Hit, bool) {
	return ix.cast(r, f, clip, false)
}

// RayBrute is Ray without the BVH: it tests every triangle. It exists to
// check the BVH.
func (ix *Index) RayBrute(r scene.Ray, f Filter) (Hit, bool) {
	return ix.cast(r, f, nil, true)
}

// RayBruteClip is RayClip without the BVH.
func (ix *Index) RayBruteClip(r scene.Ray, f Filter, clip Keeper) (Hit, bool) {
	return ix.cast(r, f, clip, true)
}

func (ix *Index) cast(r scene.Ray, f Filter, clip Keeper, brute bool) (Hit, bool) {
	dir, ok := usableRay(r)
	if !ok {
		return noHit, false
	}
	r.Dir = dir
	accept := func(t float64) bool { return clip == nil || clip.Keeps(r.At(t)) }
	var best Hit
	found := false
	for i, b := range ix.bodies {
		if b.mesh == nil || (f != nil && !f(i)) {
			continue
		}
		// Work relative to the mesh origin, where float32 positions are exact.
		o := r.Origin.Sub(ix.origin(i))
		var c candidate
		if brute {
			for t := range len(b.tris) / 9 {
				if tt, ok := hitTriangle(o, r.Dir, b.tris[9*t:9*t+9]); ok && accept(tt) && c.better(tt, t) {
					c = candidate{t: tt, tri: t, ok: true}
				}
			}
		} else if len(b.nodes) > 0 {
			b.walk(0, o, r.Dir, accept, &c)
		}
		if !c.ok || (found && c.t >= best.T) {
			continue
		}
		face := 0
		if c.tri < len(b.mesh.TriFace) {
			face = int(b.mesh.TriFace[c.tri])
		}
		best = Hit{Body: i, Triangle: c.tri, Face: face, Back: b.back(c.tri, r.Dir), T: c.t, Point: r.At(c.t)}
		found = true
	}
	return best, found
}

// back reports whether the direction d meets triangle t from behind: it points
// along the triangle's counter-clockwise normal.
func (b *body) back(t int, d r3.Vec) bool {
	tri := b.tris[9*t : 9*t+9]
	e1 := r3.Vec{X: tri[3] - tri[0], Y: tri[4] - tri[1], Z: tri[5] - tri[2]}
	e2 := r3.Vec{X: tri[6] - tri[0], Y: tri[7] - tri[1], Z: tri[8] - tri[2]}
	return e1.Cross(e2).Dot(d) > 0
}

// maxCoordMM is the largest ray origin coordinate picking accepts: far beyond
// any float32 mesh, small enough that the arithmetic keeps its precision.
const maxCoordMM = 1e9

// usableRay returns the ray's unit direction, or false when the origin is not
// finite or beyond maxCoordMM, or the direction is zero or not finite.
func usableRay(r scene.Ray) (r3.Vec, bool) {
	for _, v := range [...]float64{r.Origin.X, r.Origin.Y, r.Origin.Z} {
		if !(math.Abs(v) <= maxCoordMM) {
			return r3.Vec{X: 0, Y: 0, Z: 0}, false
		}
	}
	return r.Dir.Normalize()
}

// walk visits the nodes the ray enters before the best distance so far.
func (b *body) walk(at int, o, d r3.Vec, accept func(float64) bool, c *candidate) {
	n := &b.nodes[at]
	tEnter, ok := hitBox(o, d, n.lo, n.hi)
	if !ok || (c.ok && tEnter > c.t+boxSlack*(1+math.Abs(c.t))) {
		return
	}
	if n.count > 0 {
		for _, t := range b.order[n.first : n.first+n.count] {
			if tt, ok := hitTriangle(o, d, b.tris[9*int(t):9*int(t)+9]); ok && accept(tt) && c.better(tt, int(t)) {
				*c = candidate{t: tt, tri: int(t), ok: true}
			}
		}
		return
	}
	b.walk(int(n.left), o, d, accept, c)
	b.walk(int(n.left)+1, o, d, accept, c)
}

// boxSlack widens boxes, and the distances compared against them, by a relative
// amount so rounding in the slab test cannot cull a triangle the exact test
// accepts.
const boxSlack = 1e-9

// hitBox returns the distance at which the ray enters the box, or false when
// it misses it or the box lies behind the origin.
func hitBox(o, d r3.Vec, lo, hi [3]float64) (float64, bool) {
	tMin, tMax := 0.0, math.Inf(1)
	for c, oc := range [3]float64{o.X, o.Y, o.Z} {
		dc := [3]float64{d.X, d.Y, d.Z}[c]
		pad := boxSlack * (1 + math.Abs(lo[c]) + math.Abs(hi[c]))
		l, h := lo[c]-pad, hi[c]+pad
		if dc == 0 {
			if oc < l || oc > h {
				return 0, false
			}
			continue
		}
		t0, t1 := (l-oc)/dc, (h-oc)/dc
		if t0 > t1 {
			t0, t1 = t1, t0
		}
		// The distances carry relative rounding error, large when the origin is
		// far from the box, so widen them the same way.
		if !math.IsInf(t0, 0) {
			t0 -= boxSlack * math.Abs(t0)
		}
		if !math.IsInf(t1, 0) {
			t1 += boxSlack * math.Abs(t1)
		}
		tMin, tMax = max(tMin, t0), min(tMax, t1)
		if tMin > tMax {
			return 0, false
		}
	}
	return tMin, true
}

// hitTriangle is a two-sided Moller-Trumbore test of the ray (o, d) against
// the triangle in tri, nine floats. Rays through an edge or vertex hit. It
// returns the distance, which is at least zero, and whether the ray hits.
func hitTriangle(o, d r3.Vec, tri []float64) (float64, bool) {
	a := r3.Vec{X: tri[0], Y: tri[1], Z: tri[2]}
	e1 := r3.Vec{X: tri[3] - tri[0], Y: tri[4] - tri[1], Z: tri[5] - tri[2]}
	e2 := r3.Vec{X: tri[6] - tri[0], Y: tri[7] - tri[1], Z: tri[8] - tri[2]}
	p := d.Cross(e2)
	det := e1.Dot(p)
	if det == 0 || math.IsNaN(det) {
		return 0, false
	}
	inv := 1 / det
	s := o.Sub(a)
	u := s.Dot(p) * inv
	if u < 0 || u > 1 {
		return 0, false
	}
	q := s.Cross(e1)
	v := d.Dot(q) * inv
	if v < 0 || u+v > 1 {
		return 0, false
	}
	t := e2.Dot(q) * inv
	if !(t >= 0) || math.IsInf(t, 0) {
		return 0, false
	}
	return t, true
}
