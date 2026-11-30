package pick

import (
	"math"

	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/r3"
)

// noEdge is the zero EdgeHit returned with a false flag.
var noEdge = EdgeHit{Body: 0, Segment: 0, Chain: 0, Distance: 0, Depth: 0, Point: r3.Vec{X: 0, Y: 0, Z: 0}}

// EdgeHit is the feature edge nearest to a pixel.
type EdgeHit struct {
	// Body is the index of the mesh.
	Body int
	// Segment is the index of the segment in the mesh's EdgeSegments, two
	// points per segment.
	Segment int
	// Chain is the mesh chain id of the segment.
	Chain int
	// Distance is the distance from the pixel to the segment in pixels.
	Distance float64
	// Depth is the distance of the nearest point along the view direction in mm.
	Depth float64
	// Point is the nearest point of the segment to the pixel, in world
	// coordinates. Its position along the segment is found in pixel space.
	Point r3.Vec
}

// tieBandPx is the pixel distance within which two edges count as equally
// near, so the one closer to the eye wins.
const tieBandPx = 0.25

// Edge returns the feature edge nearest to the pixel (x, y), within tolPx
// pixels, that is not hidden behind a surface. surfaceDepth is the depth of the
// surface under the pixel along the view direction in mm, or +Inf when there is
// none; an edge deeper than surfaceDepth+slack is hidden. Segments with an
// endpoint on or behind the camera plane are skipped. Edges at nearly the same
// pixel distance are ordered by depth. A segment with both ends on the cut-away
// side of clip, which may be nil, is skipped.
func (ix *Index) Edge(
	cam scene.Camera, vp scene.Viewport, x, y, tolPx, surfaceDepth, slack float64, f Filter, clip Keeper,
) (EdgeHit, bool) {
	_, _, forward, ok := cam.Basis()
	if !ok || !finite(x, y, tolPx, slack) || !(vp.Width >= 1) || !(vp.Height >= 1) {
		return noEdge, false
	}
	viewProj := cam.ViewProj(vp.Aspect())
	best := noEdge
	found := false
	for i, b := range ix.bodies {
		if b.mesh == nil || (f != nil && !f(i)) {
			continue
		}
		origin := ix.origin(i)
		mvp := viewProj.Mul(scene.Translation(origin))
		seg := b.mesh.EdgeSegments
		for k := range len(seg) / 6 {
			p0, ok0 := toPixel(mvp, seg[6*k:6*k+3], vp)
			p1, ok1 := toPixel(mvp, seg[6*k+3:6*k+6], vp)
			if !ok0 || !ok1 {
				continue
			}
			dist, s := segmentDistance(x, y, p0, p1)
			if dist > tolPx {
				continue
			}
			a := worldPoint(origin, seg[6*k:6*k+3])
			c := worldPoint(origin, seg[6*k+3:6*k+6])
			if clip != nil && !clip.Keeps(a) && !clip.Keeps(c) {
				continue
			}
			pt := a.Add(c.Sub(a).Scale(s))
			depth := pt.Sub(cam.Eye).Dot(forward)
			if depth > surfaceDepth+slack {
				continue
			}
			cand := EdgeHit{Body: i, Segment: k, Chain: int(b.mesh.EdgeChain[k]), Distance: dist, Depth: depth, Point: pt}
			if !found || edgeBetter(cand, best) {
				best, found = cand, true
			}
		}
	}
	return best, found
}

// edgeBetter orders candidates: clearly nearer in pixels first, then nearer to
// the eye, then lower body and segment.
func edgeBetter(a, b EdgeHit) bool {
	if math.Abs(a.Distance-b.Distance) > tieBandPx {
		return a.Distance < b.Distance
	}
	if a.Depth != b.Depth {
		return a.Depth < b.Depth
	}
	if a.Body != b.Body {
		return a.Body < b.Body
	}
	return a.Segment < b.Segment
}

func worldPoint(origin r3.Vec, p []float32) r3.Vec {
	return r3.Vec{X: float64(p[0]) + origin.X, Y: float64(p[1]) + origin.Y, Z: float64(p[2]) + origin.Z}
}

// toPixel projects a mesh-local point with the model-view-projection matrix.
func toPixel(mvp scene.Mat4, p []float32, vp scene.Viewport) ([2]float64, bool) {
	h := mvp.Transform(r3.Vec{X: float64(p[0]), Y: float64(p[1]), Z: float64(p[2])})
	if !(h[3] > 0) {
		return [2]float64{}, false
	}
	return [2]float64{(h[0]/h[3] + 1) * vp.Width / 2, (1 - h[1]/h[3]) * vp.Height / 2}, true
}

// segmentDistance returns the distance from (x, y) to the segment a-b and the
// parameter in [0, 1] of the nearest point.
func segmentDistance(x, y float64, a, b [2]float64) (dist, s float64) {
	dx, dy := b[0]-a[0], b[1]-a[1]
	l2 := dx*dx + dy*dy
	if l2 > 0 {
		s = max(0, min(1, ((x-a[0])*dx+(y-a[1])*dy)/l2))
	}
	return math.Hypot(x-(a[0]+s*dx), y-(a[1]+s*dy)), s
}

func finite(vs ...float64) bool {
	for _, v := range vs {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

// VertexHit is the feature edge end nearest to a pixel.
type VertexHit struct {
	// Body is the index of the mesh.
	Body int
	// Point is the vertex in world coordinates.
	Point r3.Vec
	// Distance is the distance from the pixel to the vertex in pixels.
	Distance float64
	// Depth is the vertex's distance along the view direction in mm.
	Depth float64
}

// Vertex returns the end of a feature edge segment nearest to the pixel (x, y),
// within tolPx pixels, that is not hidden behind a surface (see Edge for
// surfaceDepth and slack) and is on the kept side of clip, which may be nil. These
// are the corners of the body: snapping a measurement to one gives its exact
// position. Equal distances go to the nearer vertex, then the lower body.
func (ix *Index) Vertex(
	cam scene.Camera, vp scene.Viewport, x, y, tolPx, surfaceDepth, slack float64, f Filter, clip Keeper,
) (VertexHit, bool) {
	_, _, forward, ok := cam.Basis()
	if !ok || !finite(x, y, tolPx, slack) || !(vp.Width >= 1) || !(vp.Height >= 1) {
		return noVertex, false
	}
	viewProj := cam.ViewProj(vp.Aspect())
	best := noVertex
	found := false
	for i, b := range ix.bodies {
		if b.mesh == nil || (f != nil && !f(i)) {
			continue
		}
		origin := ix.origin(i)
		mvp := viewProj.Mul(scene.Translation(origin))
		seg := b.mesh.EdgeSegments
		for k := range len(seg) / 3 {
			p, ok := toPixel(mvp, seg[3*k:3*k+3], vp)
			if !ok {
				continue
			}
			dist := math.Hypot(p[0]-x, p[1]-y)
			if dist > tolPx {
				continue
			}
			w := worldPoint(origin, seg[3*k:3*k+3])
			if clip != nil && !clip.Keeps(w) {
				continue
			}
			depth := w.Sub(cam.Eye).Dot(forward)
			if depth > surfaceDepth+slack {
				continue
			}
			cand := VertexHit{Body: i, Point: w, Distance: dist, Depth: depth}
			if !found || vertexBetter(cand, best) {
				best, found = cand, true
			}
		}
	}
	return best, found
}

var noVertex = VertexHit{Body: 0, Point: r3.Vec{X: 0, Y: 0, Z: 0}, Distance: 0, Depth: 0}

func vertexBetter(a, b VertexHit) bool {
	if math.Abs(a.Distance-b.Distance) > tieBandPx {
		return a.Distance < b.Distance
	}
	if a.Depth != b.Depth {
		return a.Depth < b.Depth
	}
	return a.Body < b.Body
}
