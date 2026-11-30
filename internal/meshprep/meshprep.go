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
}

// Prepare builds the GPU arrays for m. ctx and m must not be nil. A mesh with
// more than opt.MaxTriangles triangles, or one whose coordinates relative to
// its centre do not fit in float32, is load.ErrLimit.
func Prepare(ctx context.Context, m *decad.MeshBody, opt Options) (*Mesh, error) {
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
	}
	if err := checkRange(box.Min, box.Max, out.Origin); err != nil {
		return nil, err
	}
	verts, tris := m.Vertices(), m.Triangles()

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
	out.buildEdges(verts, tris, faces, math.Cos(opt.CreaseAngle))
	return out, nil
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

// buildEdges fills EdgeSegments.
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
	for i := 0; i < len(edges); {
		j := i + 1
		for j < len(edges) && edges[j].lo == edges[i].lo && edges[j].hi == edges[i].hi {
			j++
		}
		run := edges[i:j]
		i = j
		if len(run) == 2 && faces[run[0].tri].unit.Dot(faces[run[1].tri].unit) >= cosCrease {
			continue
		}
		for _, v := range [2]int32{run[0].lo, run[0].hi} {
			local := verts[v].Sub(m.Origin)
			m.EdgeSegments = append(m.EdgeSegments, float32(local.X), float32(local.Y), float32(local.Z))
		}
	}
}
