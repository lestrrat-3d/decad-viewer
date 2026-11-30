package pick_test

import (
	"math"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/meshprep"
	"github.com/lestrrat-3d/decad-viewer/internal/pick"
	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// segmentEnds returns the world endpoints of segment k of the mesh.
func segmentEnds(m *meshprep.Mesh, k int) (r3.Vec, r3.Vec) {
	p := func(o int) r3.Vec {
		return r3.Vec{
			X: float64(m.EdgeSegments[6*k+o]) + m.Origin.X, Y: float64(m.EdgeSegments[6*k+o+1]) + m.Origin.Y,
			Z: float64(m.EdgeSegments[6*k+o+2]) + m.Origin.Z,
		}
	}
	return p(0), p(3)
}

// front is an orthographic camera 64 mm in front of the box (eye on -Y), 1/8
// mm per pixel, looking at (10, 0, 2.5): the box spans x 0..20 and z 0..5, so
// its bottom front edge is on row 84 and its top edges on row 44.
func front() (scene.Camera, scene.Viewport) {
	return scene.Camera{
		Projection: scene.Orthographic,
		Eye:        r3.Vec{X: 10, Y: -64, Z: 2.5}, Target: r3.Vec{X: 10, Y: 0, Z: 2.5}, Up: r3.Vec{X: 0, Y: 0, Z: 1},
		HalfHeight: 8, FovY: 0, Near: 1, Far: 100,
	}, scene.Viewport{Width: 256, Height: 128}
}

// TestEdgePick catches an edge pick that returns the wrong segment, ignores
// the tolerance or ignores depth: in the front view the box's bottom front
// edge (y = 0, z = 0) and bottom back edge (y = 10, z = 0) project to the same
// pixels, and a pixel one row off that line picks the front one; a pixel more
// than the tolerance from every edge picks nothing.
func TestEdgePick(t *testing.T) {
	m := prepared(t, "box")[0]
	ix := pick.NewIndex([]*meshprep.Mesh{m})
	cam, vp := front()

	hit, ok := ix.Edge(cam, vp, 128, 85, 3, math.Inf(1), 0, nil, nil)
	require.True(t, ok)
	a, b := segmentEnds(m, hit.Segment)
	require.Equal(t, 0.0, a.Y)
	require.Equal(t, 0.0, b.Y)
	require.Equal(t, 0.0, a.Z)
	require.Equal(t, 0.0, b.Z)
	require.InDelta(t, 1, hit.Distance, vtest.Bound(256, 32))
	require.InDelta(t, 64, hit.Depth, vtest.Bound(64, 32)) // the eye is 64 mm in front of y = 0
	require.Equal(t, int(m.EdgeChain[hit.Segment]), hit.Chain)

	_, ok = ix.Edge(cam, vp, 128, 64, 3, math.Inf(1), 0, nil, nil)
	require.False(t, ok, "pixel (128, 64) is 20 px from the nearest edge")
	_, ok = ix.Edge(cam, vp, 128, 87.5, 3, math.Inf(1), 0, nil, nil)
	require.False(t, ok, "3.5 px is outside a 3 px tolerance")
}

// TestEdgeHiddenBehindSurface catches edges picked through solid material:
// seen from the default iso view, the box edge at x = 0, y = 10 is behind the
// body. With no surface it is the nearest edge to its own midpoint; with the
// surface that the ray through the midpoint meets, it is hidden.
func TestEdgeHiddenBehindSurface(t *testing.T) {
	m := prepared(t, "box")[0]
	ix := pick.NewIndex([]*meshprep.Mesh{m})
	vp := scene.Viewport{Width: 640, Height: 480}
	s := scene.Fit(scene.Bounds{Min: m.Min, Max: m.Max}, vp.Aspect(), scene.Perspective)
	cam := s.Camera
	mid := r3.Vec{X: 0, Y: 10, Z: 2.5}
	x, y, _, ok := cam.ToPixel(mid, vp)
	require.True(t, ok)

	hit, ok := ix.Edge(cam, vp, x, y, 2, math.Inf(1), 0, nil, nil)
	require.True(t, ok)
	a, b := segmentEnds(m, hit.Segment)
	require.Equal(t, r3.Vec{X: 0, Y: 10, Z: 0}.Add(r3.Vec{X: 0, Y: 0, Z: 0}), minZ(a, b))
	require.Equal(t, r3.Vec{X: 0, Y: 10, Z: 5}, maxZ(a, b))

	ray, ok := cam.Ray(x, y, vp)
	require.True(t, ok)
	surface, ok := ix.Ray(ray, nil)
	require.True(t, ok)
	_, _, forward, ok := cam.Basis()
	require.True(t, ok)
	depth := surface.Point.Sub(cam.Eye).Dot(forward)
	_, ok = ix.Edge(cam, vp, x, y, 2, depth, 0.01, nil, nil)
	require.False(t, ok, "the back edge is hidden behind the box")
}

func minZ(a, b r3.Vec) r3.Vec {
	if a.Z < b.Z {
		return a
	}
	return b
}

func maxZ(a, b r3.Vec) r3.Vec {
	if a.Z < b.Z {
		return b
	}
	return a
}

// TestEdgeRejectsBadInput catches NaN pixels and an empty viewport producing
// a pick.
func TestEdgeRejectsBadInput(t *testing.T) {
	ix := pick.NewIndex(prepared(t, "box"))
	cam, vp := front()
	_, ok := ix.Edge(cam, vp, math.NaN(), 85, 3, math.Inf(1), 0, nil, nil)
	require.False(t, ok)
	_, ok = ix.Edge(cam, scene.Viewport{Width: 0, Height: 0}, 128, 85, 3, math.Inf(1), 0, nil, nil)
	require.False(t, ok)
	_, ok = ix.Edge(cam, vp, 128, 85, 3, math.Inf(1), 0, func(int) bool { return false }, nil)
	require.False(t, ok)
}

// TestVertexPick catches a snap to the wrong corner or through the body: in the
// front view the corner (0, 0, 0) is at pixel (48, 84); a click 3 px away picks
// exactly that corner, the coincident back corner (0, 10, 0) loses on depth, a
// click 20 px away picks nothing, and a hidden corner is refused once the surface
// depth is given.
func TestVertexPick(t *testing.T) {
	m := prepared(t, "box")[0]
	ix := pick.NewIndex([]*meshprep.Mesh{m})
	cam, vp := front()

	v, ok := ix.Vertex(cam, vp, 51, 82, 8, math.Inf(1), 0, nil, nil)
	require.True(t, ok)
	require.Equal(t, r3.Vec{X: 0, Y: 0, Z: 0}, v.Point)
	require.InDelta(t, math.Hypot(3, 2), v.Distance, vtest.Bound(256, 32))

	_, ok = ix.Vertex(cam, vp, 70, 64, 8, math.Inf(1), 0, nil, nil)
	require.False(t, ok)
	_, ok = ix.Vertex(cam, vp, 51, 82, 8, 10, 0, nil, nil)
	require.False(t, ok, "the corner lies behind the given surface depth")
	_, ok = ix.Vertex(cam, vp, 51, 82, 8, math.Inf(1), 0, nil, &pick.Clip{Normal: r3.Vec{X: 1, Y: 0, Z: 0}, D: 5})
	require.False(t, ok, "the corner is cut away")
	_, ok = ix.Vertex(cam, vp, math.NaN(), 82, 8, math.Inf(1), 0, nil, nil)
	require.False(t, ok)
}
