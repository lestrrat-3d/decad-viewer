// Package meshprep is layer L3: it turns a decad.MeshBody into the arrays the
// GPU draws. Positions are recentred on the mesh's bounds centre before they
// become float32, normals are smoothed across shallow creases and split across
// sharp ones, and feature edges become line segments. It never recovers from a
// panic.
package meshprep

import (
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/r3"
)

// Options configures Prepare.
type Options struct {
	// CreaseAngle is the angle in radians between two faces at or above which
	// a normal is split and an edge is drawn. It must be in (0, pi).
	CreaseAngle float64
	// MaxTriangles is the most triangles Prepare accepts.
	MaxTriangles int
}

// DefaultOptions returns the viewer's options: a 30 degree crease angle.
func DefaultOptions() Options {
	return Options{CreaseAngle: math.Pi / 6, MaxTriangles: load.DefaultLimits().MaxTriangles}
}

// Mesh is a mesh ready for upload. Triangle i of the output comes from the
// i-th source triangle that has area.
type Mesh struct {
	// Origin is the bounds centre in mm. Every position is relative to it.
	Origin r3.Vec
	// Min and Max are the source bounds in mm.
	Min, Max r3.Vec
	// Positions holds x, y, z per output vertex: float32(source - Origin).
	Positions []float32
	// Normals holds the unit normal x, y, z per output vertex.
	Normals []float32
	// Indices holds three output vertex indices per triangle, in the source
	// winding.
	Indices []uint32
	// EdgeSegments holds two endpoints (x, y, z each) per feature edge,
	// relative to Origin. Feature edges are boundary edges, edges shared by
	// three or more triangles, and edges whose two faces meet at or above the
	// crease angle.
	EdgeSegments []float32
	// Degenerate counts source triangles without area, which Prepare drops.
	Degenerate int
	// TriFace is the face id of each output triangle. A face is a connected
	// set of triangles that meet across edges at less than the crease angle,
	// so a box has 6 faces and a cylinder wall is one face. The mesh has no
	// source faces: a tangent fillet merges with its neighbours. Face ids run
	// from 0 in order of each face's first triangle.
	TriFace []int32
	// Faces is the number of faces.
	Faces int
	// EdgeChain is the chain id of each feature edge segment, in segment
	// order. A chain is a run of segments that continue each other at
	// vertices where exactly two feature edges meet and the direction turns by
	// less than 60 degrees, so a box edge is one chain and a circle's rim is one
	// closed chain. Chain ids run from 0 in order of each chain's first
	// segment.
	EdgeChain []int32
	// Chains is the number of chains.
	Chains int
}

// Prepare builds the GPU arrays for m. ctx and m must not be nil. A mesh with
// more than opt.MaxTriangles triangles, or one whose coordinates relative to
// its centre do not fit in float32, is load.ErrLimit.
func Prepare(ctx context.Context, m *decad.MeshBody, opt Options) (*Mesh, error) {
	return PrepareIdentity(ctx, m, nil, opt)
}

// PrepareIdentity is Prepare for a mesh whose faces and edges decad states.
// With a non-nil id, a face is decad's face and an edge is decad's edge: the
// triangles of face k carry id k and the segments of edge e carry chain e, so
// a tangent fillet stays its own face and a small circle stays one edge. A
// seam edge, whose two uses lie in one face, is not drawn. With a nil id the
// faces and chains are found from the crease angle, as Prepare does. An id
// that does not fit the mesh is load.ErrMalformed.
func PrepareIdentity(ctx context.Context, m *decad.MeshBody, id *load.Identity, opt Options) (*Mesh, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if n := m.Report().Triangles; n > opt.MaxTriangles {
		return nil, fmt.Errorf("%w: mesh has %d triangles, limit %d", load.ErrLimit, n, opt.MaxTriangles)
	}
	box := m.Bounds()
	out := &Mesh{
		Origin: box.Min.Add(box.Max).Scale(0.5), Min: box.Min, Max: box.Max,
		Positions: nil, Normals: nil, Indices: nil, EdgeSegments: nil, Degenerate: 0,
		TriFace: nil, Faces: 0, EdgeChain: nil, Chains: 0,
	}
	if err := checkRange(box.Min, box.Max, out.Origin); err != nil {
		return nil, err
	}
	verts, tris := m.Vertices(), m.Triangles()
	if id != nil {
		if err := checkIdentity(id, len(verts), len(tris)); err != nil {
			return nil, err
		}
	}

	faces, err := faceNormals(ctx, verts, tris)
	if err != nil {
		return nil, err
	}
	for _, f := range faces {
		if !f.ok {
			out.Degenerate++
		}
	}
	if err := out.buildSurface(ctx, verts, tris, faces, math.Cos(opt.CreaseAngle)); err != nil {
		return nil, err
	}
	if id != nil {
		out.applyIdentity(verts, faces, id)
		return out, nil
	}
	out.buildEdges(verts, tris, faces, math.Cos(opt.CreaseAngle))
	return out, nil
}

// checkIdentity fails unless id names a face for every one of the nTris
// triangles and only vertices below nVerts.
func checkIdentity(id *load.Identity, nVerts, nTris int) error {
	if len(id.TriFace) != nTris || len(id.EdgeVerts) != len(id.Edges) || len(id.Seam) != len(id.Edges) {
		return fmt.Errorf("%w: identity has %d triangles, mesh has %d", load.ErrMalformed, len(id.TriFace), nTris)
	}
	for _, f := range id.TriFace {
		if f < 0 || int(f) >= len(id.Faces) {
			return fmt.Errorf("%w: identity names face %d of %d", load.ErrMalformed, f, len(id.Faces))
		}
	}
	for _, e := range id.EdgeVerts {
		for _, v := range e {
			if v < 0 || v >= nVerts {
				return fmt.Errorf("%w: identity names vertex %d of %d", load.ErrMalformed, v, nVerts)
			}
		}
	}
	return nil
}

// applyIdentity fills TriFace, Faces, EdgeSegments, EdgeChain and Chains from
// decad's faces and edges. Each edge is the run of mesh vertices decad lists
// along it, one segment per consecutive pair; a pair of equal vertices is
// skipped.
func (m *Mesh) applyIdentity(verts []r3.Vec, faces []face, id *load.Identity) {
	m.TriFace = make([]int32, 0, len(m.Indices)/3)
	for i := range faces {
		if faces[i].ok {
			m.TriFace = append(m.TriFace, id.TriFace[i])
		}
	}
	m.Faces = len(id.Faces)
	for e, run := range id.EdgeVerts {
		if id.Seam[e] {
			continue
		}
		for k := 0; k+1 < len(run); k++ {
			if run[k] == run[k+1] {
				continue
			}
			for _, v := range [2]int{run[k], run[k+1]} {
				local := verts[v].Sub(m.Origin)
				m.EdgeSegments = append(m.EdgeSegments, float32(local.X), float32(local.Y), float32(local.Z))
			}
			m.EdgeChain = append(m.EdgeChain, int32(e))
		}
	}
	m.Chains = len(id.Edges)
}

// checkRange fails when a position relative to the origin would overflow
// float32.
func checkRange(lo, hi, origin r3.Vec) error {
	for _, c := range [...]float64{
		lo.X - origin.X, lo.Y - origin.Y, lo.Z - origin.Z, hi.X - origin.X, hi.Y - origin.Y, hi.Z - origin.Z,
	} {
		if math.IsNaN(c) || math.IsInf(c, 0) || math.Abs(c) > math.MaxFloat32 {
			return fmt.Errorf("%w: mesh extent does not fit in float32", load.ErrLimit)
		}
	}
	return nil
}

// face is a triangle's geometry: the unit normal, and the cross product, whose
// length is twice the area, used as the smoothing weight.
type face struct {
	unit  r3.Vec
	cross r3.Vec
	ok    bool
}

const cancelStride = 4096

// faceNormals computes every triangle's normal in float64. A triangle whose
// cross product is zero or not finite has no normal and is marked not ok.
func faceNormals(ctx context.Context, verts []r3.Vec, tris [][3]int) ([]face, error) {
	faces := make([]face, len(tris))
	for i, t := range tris {
		if i%cancelStride == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		a, b, c := verts[t[0]], verts[t[1]], verts[t[2]]
		cross := b.Sub(a).Cross(c.Sub(a))
		unit, ok := cross.Normalize()
		if !ok || !finiteVec(unit) || !finiteVec(cross) {
			continue
		}
		faces[i] = face{unit: unit, cross: cross, ok: true}
	}
	return faces, nil
}

func finiteVec(v r3.Vec) bool {
	return !math.IsNaN(v.X+v.Y+v.Z) && !math.IsInf(v.X+v.Y+v.Z, 0)
}

// corner names one corner of one triangle.
type corner struct {
	tri, slot int32
}

// buildSurface fills Positions, Normals and Indices. At each source vertex the
// incident triangles are grouped greedily: a triangle joins the first group
// whose accumulated normal is within the crease angle of the triangle's normal,
// and otherwise starts a group. Each group becomes one output vertex whose
// normal is the area-weighted sum of its triangles' normals.
func (m *Mesh) buildSurface(ctx context.Context, verts []r3.Vec, tris [][3]int, faces []face, cosCrease float64) error {
	// Incident corners per vertex, in triangle order, as a compressed row layout.
	start := make([]int32, len(verts)+1)
	for i, t := range tris {
		if !faces[i].ok {
			continue
		}
		for _, v := range t {
			start[v+1]++
		}
	}
	for i := range verts {
		start[i+1] += start[i]
	}
	fill := slices.Clone(start[:len(verts)])
	incident := make([]corner, start[len(verts)])
	for i, t := range tris {
		if !faces[i].ok {
			continue
		}
		for slot, v := range t {
			incident[fill[v]] = corner{tri: int32(i), slot: int32(slot)}
			fill[v]++
		}
	}

	kept := len(tris) - m.Degenerate
	m.Indices = make([]uint32, 3*kept)
	// output[i*3+slot] is the output vertex of corner slot of source triangle i.
	output := make([]uint32, 3*len(tris))
	var sums []r3.Vec
	for v := range verts {
		if v%cancelStride == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		first := len(sums)
		for _, c := range incident[start[v]:start[v+1]] {
			f := faces[c.tri]
			id := -1
			for g := first; g < len(sums); g++ {
				dir, ok := sums[g].Normalize()
				if ok && dir.Dot(f.unit) >= cosCrease {
					id = g
					break
				}
			}
			if id < 0 {
				id = len(sums)
				sums = append(sums, r3.Vec{X: 0, Y: 0, Z: 0})
				local := verts[v].Sub(m.Origin)
				m.Positions = append(m.Positions, float32(local.X), float32(local.Y), float32(local.Z))
			}
			sums[id] = sums[id].Add(f.cross)
			output[int(c.tri)*3+int(c.slot)] = uint32(id)
		}
	}

	m.Normals = make([]float32, 0, 3*len(sums))
	for _, s := range sums {
		n, _ := s.Normalize()
		m.Normals = append(m.Normals, float32(n.X), float32(n.Y), float32(n.Z))
	}
	k := 0
	for i := range tris {
		if !faces[i].ok {
			continue
		}
		copy(m.Indices[k:k+3], output[i*3:i*3+3])
		k += 3
	}
	return nil
}

// edge is one undirected triangle edge: its vertices in ascending order and
// the triangle that uses it.
type edge struct {
	lo, hi int32
	tri    int32
}

// buildEdges fills EdgeSegments, EdgeChain, TriFace and Faces. Triangles that
// share a smooth edge belong to one face; feature edges that continue each
// other belong to one chain.
func (m *Mesh) buildEdges(verts []r3.Vec, tris [][3]int, faces []face, cosCrease float64) {
	edges := make([]edge, 0, 3*(len(tris)-m.Degenerate))
	for i, t := range tris {
		if !faces[i].ok {
			continue
		}
		for k := range 3 {
			a, b := int32(t[k]), int32(t[(k+1)%3])
			edges = append(edges, edge{lo: min(a, b), hi: max(a, b), tri: int32(i)})
		}
	}
	slices.SortFunc(edges, func(a, b edge) int {
		if a.lo != b.lo {
			return int(a.lo) - int(b.lo)
		}
		if a.hi != b.hi {
			return int(a.hi) - int(b.hi)
		}
		return int(a.tri) - int(b.tri)
	})
	faceSets := newDisjointSet(len(tris))
	var featureEdges [][2]int32
	for i := 0; i < len(edges); {
		j := i + 1
		for j < len(edges) && edges[j].lo == edges[i].lo && edges[j].hi == edges[i].hi {
			j++
		}
		run := edges[i:j]
		i = j
		if len(run) == 2 && faces[run[0].tri].unit.Dot(faces[run[1].tri].unit) >= cosCrease {
			faceSets.union(int(run[0].tri), int(run[1].tri))
			continue
		}
		featureEdges = append(featureEdges, [2]int32{run[0].lo, run[0].hi})
		for _, v := range [2]int32{run[0].lo, run[0].hi} {
			local := verts[v].Sub(m.Origin)
			m.EdgeSegments = append(m.EdgeSegments, float32(local.X), float32(local.Y), float32(local.Z))
		}
	}
	m.assignFaces(faceSets, faces)
	m.assignChains(verts, featureEdges)
}

// assignFaces numbers the faces in order of each face's first output triangle.
func (m *Mesh) assignFaces(sets *disjointSet, faces []face) {
	ids := map[int]int32{}
	m.TriFace = make([]int32, 0, len(m.Indices)/3)
	for i := range faces {
		if !faces[i].ok {
			continue
		}
		root := sets.find(i)
		id, ok := ids[root]
		if !ok {
			id = int32(len(ids))
			ids[root] = id
		}
		m.TriFace = append(m.TriFace, id)
	}
	m.Faces = len(ids)
}

// assignChains numbers the feature edge chains. Two segments continue each
// other at a vertex that exactly two feature edges share, when the direction
// turns by less than chainTurn.
func (m *Mesh) assignChains(verts []r3.Vec, feature [][2]int32) {
	sets := newDisjointSet(len(feature))
	// at[v] holds the feature edges at vertex v, up to three, since only a
	// count of exactly two matters.
	type incident struct {
		n   int
		ids [2]int32
	}
	at := map[int32]*incident{}
	for k, e := range feature {
		for _, v := range e {
			in := at[v]
			if in == nil {
				in = new(incident)
				at[v] = in
			}
			if in.n < 2 {
				in.ids[in.n] = int32(k)
			}
			in.n++
		}
	}
	cosTurn := math.Cos(chainTurn)
	for v, in := range at {
		if in.n != 2 {
			continue
		}
		d0, ok0 := edgeDirAway(verts, feature[in.ids[0]], v)
		d1, ok1 := edgeDirAway(verts, feature[in.ids[1]], v)
		// Continuing edges leave the vertex in opposite directions.
		if ok0 && ok1 && -d0.Dot(d1) >= cosTurn {
			sets.union(int(in.ids[0]), int(in.ids[1]))
		}
	}
	ids := map[int]int32{}
	m.EdgeChain = make([]int32, len(feature))
	for k := range feature {
		root := sets.find(k)
		id, ok := ids[root]
		if !ok {
			id = int32(len(ids))
			ids[root] = id
		}
		m.EdgeChain[k] = id
	}
	m.Chains = len(ids)
}

// chainTurn is the largest direction change at a vertex that still joins two
// feature edges into one chain: a hexagon's corners join, a box corner does not.
const chainTurn = math.Pi / 3

// edgeDirAway returns the unit direction of the edge e leaving its vertex v.
func edgeDirAway(verts []r3.Vec, e [2]int32, v int32) (r3.Vec, bool) {
	other := e[0]
	if other == v {
		other = e[1]
	}
	return verts[other].Sub(verts[v]).Normalize()
}

// disjointSet is a union-find over 0..n-1.
type disjointSet struct{ parent []int32 }

func newDisjointSet(n int) *disjointSet {
	p := make([]int32, n)
	for i := range p {
		p[i] = int32(i)
	}
	return &disjointSet{parent: p}
}

func (d *disjointSet) find(i int) int {
	for int(d.parent[i]) != i {
		d.parent[i] = d.parent[d.parent[i]]
		i = int(d.parent[i])
	}
	return i
}

// union joins the sets of a and b under the smaller root, so ids do not depend
// on the order of unions.
func (d *disjointSet) union(a, b int) {
	ra, rb := d.find(a), d.find(b)
	if ra == rb {
		return
	}
	d.parent[max(ra, rb)] = int32(min(ra, rb))
}
