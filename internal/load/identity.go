package load

import (
	"github.com/lestrrat-3d/decad/bodywire"
)

// Identity is the face and edge identity decad states for a received body:
// the faces and edges as handles, the face of every mesh triangle and the mesh
// vertices along every edge. A body decad gives no identity for, such as a
// legacy sheet frame or an unlabelled faceted STEP product, has none.
type Identity struct {
	// Faces and Edges are decad's handles. A face or edge is named by its
	// position in these slices.
	Faces []*bodywire.Face
	Edges []*bodywire.Edge
	// TriFace is the position in Faces of the face of each triangle of the
	// body's mesh, in triangle order.
	TriFace []int32
	// EdgeVerts lists, for each edge, the indices into the mesh's vertices
	// along the edge from its start to its end.
	EdgeVerts [][]int
	// Seam is true for an edge whose two uses lie in one face. A seam is
	// not a visible edge of the surface.
	Seam []bool
}

// newIdentity builds the identity of a tessellation, or returns nil when
// decad states none.
func newIdentity(body *bodywire.Body, tess *bodywire.Tessellation) *Identity {
	faces, edges := body.Faces(), body.Edges()
	owners := tess.TriangleFaces()
	if len(faces) == 0 || owners == nil {
		return nil
	}
	index := make(map[*bodywire.Face]int32, len(faces))
	for i, f := range faces {
		index[f] = int32(i)
	}
	id := &Identity{
		Faces: faces, Edges: edges,
		TriFace: make([]int32, len(owners)), EdgeVerts: make([][]int, len(edges)), Seam: make([]bool, len(edges)),
	}
	for i, f := range owners {
		id.TriFace[i] = index[f]
	}
	for i, e := range edges {
		id.EdgeVerts[i] = tess.EdgeVertices(e)
		id.Seam[i] = e.IsSeam()
	}
	return id
}
