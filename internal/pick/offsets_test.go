package pick_test

import (
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/pick"
	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// TestOffsetPick catches a displaced body that is picked where it was: the box
// moved by (24, 0, 0) is hit at its new place, at the world point of the ray
// (z = 5), and the old place is empty. The top-down camera has 1/8 mm pixels,
// so pixel (128.5, 64.5) is x = 10.0625 and the displaced box spans x 24 to 44.
func TestOffsetPick(t *testing.T) {
	ix := pick.NewIndex(prepared(t, "box")).WithOffsets([]r3.Vec{{X: 24, Y: 0, Z: 0}})

	_, ok := ix.Ray(rayAt(t, 128.5, 64.5), nil)
	require.False(t, ok, "the box is no longer under the old position")

	// x = 34.0625 is pixel 128.5 + 24 * 8 = 320.5, outside the 256 px view, so
	// aim the ray by hand at the same plane.
	r := scene.Ray{Origin: r3.Vec{X: 34.0625, Y: 4.9375, Z: 64}, Dir: r3.Vec{X: 0, Y: 0, Z: -1}}
	hit, ok := ix.Ray(r, nil)
	require.True(t, ok)
	require.Equal(t, 59.0, hit.T)
	require.Equal(t, r3.Vec{X: 34.0625, Y: 4.9375, Z: 5}, hit.Point)

	brute, ok := ix.RayBrute(r, nil)
	require.True(t, ok)
	require.Equal(t, hit, brute, "BVH and brute force agree under an offset")
}

// TestOffsetsShareBVH catches an offset that mutates or rebuilds the index: the
// original index still hits the box in place after WithOffsets, and a slice
// shorter than the bodies leaves the rest where they are.
func TestOffsetsShareBVH(t *testing.T) {
	base := pick.NewIndex(prepared(t, "box", "plate-hole"))
	moved := base.WithOffsets([]r3.Vec{{X: 0, Y: 0, Z: 8}})

	hit, ok := base.Ray(rayAt(t, 128.5, 64.5), nil)
	require.True(t, ok)
	require.Equal(t, 59.0, hit.T)

	hit, ok = moved.Ray(rayAt(t, 128.5, 64.5), nil)
	require.True(t, ok)
	require.Equal(t, 0, hit.Body)
	require.Equal(t, 51.0, hit.T, "the box lifted by 8 mm is 8 mm nearer")

	hit, ok = moved.Ray(rayAt(t, 232.5, 64.5), nil)
	require.True(t, ok)
	require.Equal(t, 1, hit.Body)
	require.Equal(t, 60.0, hit.T, "the plate has no offset")
}

// TestOffsetEdgeAndVertex catches edge and vertex snapping that use the
// undisplaced body: the box lifted by 8 mm has its corner (0, 0, 13) at
// the pixel of (0, 0) in the top-down ortho view, which is the pixel of the
// corner (0, 0, 5) too; the reported point carries the lift.
func TestOffsetEdgeAndVertex(t *testing.T) {
	cam, vp := above()
	ix := pick.NewIndex(prepared(t, "box")).WithOffsets([]r3.Vec{{X: 0, Y: 0, Z: 8}})
	x, y, _, ok := cam.ToPixel(r3.Vec{X: 0, Y: 0, Z: 13}, vp)
	require.True(t, ok)

	v, ok := ix.Vertex(cam, vp, x, y, 2, 1e9, 0, nil, nil)
	require.True(t, ok)
	require.Equal(t, r3.Vec{X: 0, Y: 0, Z: 13}, v.Point)

	e, ok := ix.Edge(cam, vp, x, y+1, 3, 1e9, 0, nil, nil)
	require.True(t, ok)
	require.Equal(t, 13.0, e.Point.Z)
}
