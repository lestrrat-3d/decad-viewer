package pick_test

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/pick"
	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// TestClipSetKeeps catches a set that keeps what one plane cuts or cuts what all
// keep: a point is kept when every plane keeps it, the empty set keeps all, and
// a point on a plane is kept.
func TestClipSetKeeps(t *testing.T) {
	below := pick.Clip{Normal: r3.Vec{X: 0, Y: 0, Z: -1}, D: -2.5} // z <= 2.5
	left := pick.Clip{Normal: r3.Vec{X: -1, Y: 0, Z: 0}, D: -10}   // x <= 10
	set := pick.ClipSet{below, left}
	require.True(t, set.Keeps(r3.Vec{X: 10, Y: 0, Z: 2.5}), "on both planes")
	require.True(t, set.Keeps(r3.Vec{X: 0, Y: 0, Z: 0}))
	require.False(t, set.Keeps(r3.Vec{X: 11, Y: 0, Z: 0}), "cut by x")
	require.False(t, set.Keeps(r3.Vec{X: 0, Y: 0, Z: 3}), "cut by z")
	require.True(t, pick.ClipSet{}.Keeps(r3.Vec{X: 1e9, Y: 0, Z: 0}))
}

// TestRayClipSet catches a ray that stops at the first plane: the top-down ray
// over the box with z <= 2.5 and x <= 10 kept meets the inside of the bottom
// (z = 0, 64 mm along) from behind at pixel 120.5 (x = 9.0625); the ray over the cut x > 10 half misses.
// The BVH agrees with brute force over 256 random rays.
func TestRayClipSet(t *testing.T) {
	ix := pick.NewIndex(prepared(t, "box"))
	set := pick.ClipSet{
		{Normal: r3.Vec{X: 0, Y: 0, Z: -1}, D: -2.5},
		{Normal: r3.Vec{X: -1, Y: 0, Z: 0}, D: -10},
	}
	hit, ok := ix.RayClip(rayAt(t, 120.5, 64.5), nil, set)
	require.True(t, ok)
	require.Equal(t, 64.0, hit.T)
	require.True(t, hit.Back)

	// Pixel 232 is x = 23.0625 mm, over the box's cut part.
	_, ok = ix.RayClip(rayAt(t, 232.5, 64.5), nil, set)
	require.False(t, ok)

	rng := rand.New(rand.NewPCG(7, 8))
	hits := 0
	for range 256 {
		from := r3.Vec{X: rng.Float64()*60 - 20, Y: rng.Float64()*40 - 15, Z: 30 + rng.Float64()*20}
		aim := r3.Vec{X: rng.Float64() * 20, Y: rng.Float64() * 10, Z: rng.Float64() * 5}
		dir, ok := aim.Sub(from).Normalize()
		require.True(t, ok)
		r := scene.Ray{Origin: from, Dir: dir}
		fast, okFast := ix.RayClip(r, nil, set)
		slow, okSlow := ix.RayBruteClip(r, nil, set)
		require.Equal(t, okSlow, okFast)
		if !okFast {
			continue
		}
		hits++
		require.Equal(t, slow.Triangle, fast.Triangle)
		require.Equal(t, math.Float64bits(slow.T), math.Float64bits(fast.T))
	}
	require.Greater(t, hits, 32)
}
