package pick_test

import (
	"bytes"
	"encoding/binary"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/fixture"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/meshprep"
	"github.com/lestrrat-3d/decad-viewer/internal/pick"
	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/r3"
	"github.com/lestrrat-3d/units"
	"github.com/stretchr/testify/require"
)

// chordMM is the chord curved fixtures are tessellated at.
const chordMM = 0.5

// prepared decodes the named fixtures through L1 and prepares their meshes.
func prepared(t testing.TB, names ...string) []*meshprep.Mesh {
	t.Helper()
	lim := load.DefaultLimits()
	lim.ChordMM = chordMM
	out := make([]*meshprep.Mesh, 0, len(names))
	for _, name := range names {
		bodies, err := load.Decode(t.Context(), bytes.NewReader(fixture.Wire(t, name)), lim)
		require.NoError(t, err)
		m, err := meshprep.Prepare(t.Context(), bodies[0].Mesh, meshprep.DefaultOptions())
		require.NoError(t, err)
		out = append(out, m)
	}
	return out
}

// above is an orthographic camera 64 mm above (10, 5, 0) looking down -Z with
// +Y up and half height 8, on a 256 x 128 viewport: 1/8 mm per pixel, every
// value a power of two or a small integer, so ray origins are exact.
func above() (scene.Camera, scene.Viewport) {
	return scene.Camera{
		Projection: scene.Orthographic,
		Eye:        r3.Vec{X: 10, Y: 5, Z: 64}, Target: r3.Vec{X: 10, Y: 5, Z: 0}, Up: r3.Vec{X: 0, Y: 1, Z: 0},
		HalfHeight: 8, FovY: 0, Near: 1, Far: 100,
	}, scene.Viewport{Width: 256, Height: 128}
}

func rayAt(t testing.TB, x, y float64) scene.Ray {
	t.Helper()
	cam, vp := above()
	r, ok := cam.Ray(x, y, vp)
	require.True(t, ok)
	return r
}

// TestAnalyticPick catches a half-pixel offset or a wrong ray origin: the ray
// through the centre of pixel (128, 64) of the top-down view starts at
// (10.0625, 4.9375) and meets the box top face at z = 5, 59 mm along the ray.
func TestAnalyticPick(t *testing.T) {
	ix := pick.NewIndex(prepared(t, "box"))
	hit, ok := ix.Ray(rayAt(t, 128.5, 64.5), nil)
	require.True(t, ok)
	require.Equal(t, 0, hit.Body)
	require.Equal(t, 59.0, hit.T)
	require.Equal(t, r3.Vec{X: 10.0625, Y: 4.9375, Z: 5}, hit.Point)
	// The top face is the one whose triangles lie at z = 5: its normal is +Z.
	require.Equal(t, hit.Face, faceAtTop(t, prepared(t, "box")[0]))
}

// faceAtTop returns the face id of the first triangle whose vertices all have
// z = 5, from the mesh's own coordinates.
func faceAtTop(t testing.TB, m *meshprep.Mesh) int {
	t.Helper()
	for tri := range len(m.Indices) / 3 {
		onTop := true
		for k := range 3 {
			v := int(m.Indices[3*tri+k])
			onTop = onTop && float64(m.Positions[3*v+2])+m.Origin.Z == 5
		}
		if onTop {
			return int(m.TriFace[tri])
		}
	}
	require.Fail(t, "no top triangle")
	return -1
}

// TestNearestHit catches the first or farthest hit returned: the plate (z 0 to
// 4) and the box (z 0 to 5) overlap in plan, and the ray over the overlap meets
// the box, whichever body comes first; a ray over the plate alone meets the
// plate.
func TestNearestHit(t *testing.T) {
	for _, order := range [][]string{{"box", "plate-hole"}, {"plate-hole", "box"}} {
		ix := pick.NewIndex(prepared(t, order...))
		boxIdx, plateIdx := 0, 1
		if order[0] == "plate-hole" {
			boxIdx, plateIdx = 1, 0
		}
		hit, ok := ix.Ray(rayAt(t, 128.5, 64.5), nil)
		require.True(t, ok)
		require.Equal(t, boxIdx, hit.Body, "order %v", order)
		require.Equal(t, 59.0, hit.T)

		// Pixel (232, 64) is x = 23.0625 mm: over the plate, beyond the box.
		hit, ok = ix.Ray(rayAt(t, 232.5, 64.5), nil)
		require.True(t, ok)
		require.Equal(t, plateIdx, hit.Body, "order %v", order)
		require.Equal(t, 60.0, hit.T)
	}
}

// TestFilterHidesBodies catches hidden bodies being picked: with the box
// filtered out the ray over the overlap meets the plate.
func TestFilterHidesBodies(t *testing.T) {
	ix := pick.NewIndex(prepared(t, "box", "plate-hole"))
	hit, ok := ix.Ray(rayAt(t, 128.5, 64.5), func(i int) bool { return i != 0 })
	require.True(t, ok)
	require.Equal(t, 1, hit.Body)
	_, ok = ix.Ray(rayAt(t, 128.5, 64.5), func(int) bool { return false })
	require.False(t, ok)
}

// TestMiss catches false positives: pixel (0, 0) is x = -5.9 mm, outside both
// bodies, a ray pointing away from the body, and a ray that starts beyond it
// hit nothing.
func TestMiss(t *testing.T) {
	ix := pick.NewIndex(prepared(t, "box", "plate-hole"))
	_, ok := ix.Ray(rayAt(t, 0.5, 0.5), nil)
	require.False(t, ok)

	away := scene.Ray{Origin: r3.Vec{X: 10, Y: 5, Z: 64}, Dir: r3.Vec{X: 0, Y: 0, Z: 1}}
	_, ok = ix.Ray(away, nil)
	require.False(t, ok)
	below := scene.Ray{Origin: r3.Vec{X: 10, Y: 5, Z: -64}, Dir: r3.Vec{X: 0, Y: 0, Z: -1}}
	_, ok = ix.Ray(below, nil)
	require.False(t, ok)
}

// TestPickInPlacedBody catches a placement offset not applied: the cylinder's
// axis is off every world axis and its bounds centre is far from the origin;
// every ray aimed at the body hits a point within the chord of the source
// solid, by decad's own distance query.
func TestPickInPlacedBody(t *testing.T) {
	src := fixture.Build(t, "cylinder-rotated")
	m := prepared(t, "cylinder-rotated")[0]
	require.Greater(t, m.Origin.Len(), 1.0, "the fixture sits at the origin")
	ix := pick.NewIndex([]*meshprep.Mesh{m})

	rng := rand.New(rand.NewPCG(1, 2))
	hits := 0
	for range 64 {
		from := m.Origin.Add(r3.Vec{X: rng.Float64() - 0.5, Y: rng.Float64() - 0.5, Z: rng.Float64() - 0.5}.Scale(80))
		aim := m.Origin.Add(r3.Vec{X: rng.Float64() - 0.5, Y: rng.Float64() - 0.5, Z: rng.Float64() - 0.5}.Scale(4))
		dir, ok := aim.Sub(from).Normalize()
		require.True(t, ok)
		hit, ok := ix.Ray(scene.Ray{Origin: from, Dir: dir}, nil)
		if !ok {
			continue
		}
		hits++
		d, err := src.DistanceToPoint(t.Context(), hit.Point, units.Millimeters(chordMM))
		require.NoError(t, err)
		got, err := d.Value.In(units.Millimeters(1).Unit())
		require.NoError(t, err)
		bound, err := d.Bound.In(units.Millimeters(1).Unit())
		require.NoError(t, err)
		require.LessOrEqual(t, got, chordMM+bound+vtest.Bound(100, 16), "hit %v", hit.Point)
	}
	require.Greater(t, hits, 16, "too few rays hit the body")
}

// TestDifferentialPick catches acceleration bugs: over 256 rays per fixture
// the BVH and the all-triangle search return the same body, triangle and
// bit-equal hit distance, for every fixture and for a rayless miss.
func TestDifferentialPick(t *testing.T) {
	for _, name := range fixture.Names() {
		t.Run(name, func(t *testing.T) {
			m := prepared(t, name)
			ix := pick.NewIndex(m)
			rng := rand.New(rand.NewPCG(3, 4))
			hits := 0
			for range 256 {
				ext := m[0].Max.Sub(m[0].Min)
				from := m[0].Origin.Add(r3.Vec{X: rng.Float64() - 0.5, Y: rng.Float64() - 0.5, Z: rng.Float64() - 0.5}.Scale(4 * ext.Len()))
				aim := m[0].Min.Add(r3.Vec{X: rng.Float64() * ext.X, Y: rng.Float64() * ext.Y, Z: rng.Float64() * ext.Z})
				dir, ok := aim.Sub(from).Normalize()
				if !ok {
					continue
				}
				r := scene.Ray{Origin: from, Dir: dir}
				fast, okFast := ix.Ray(r, nil)
				slow, okSlow := ix.RayBrute(r, nil)
				require.Equal(t, okSlow, okFast)
				if !okFast {
					continue
				}
				hits++
				require.Equal(t, slow.Body, fast.Body)
				require.Equal(t, slow.Triangle, fast.Triangle)
				require.Equal(t, math.Float64bits(slow.T), math.Float64bits(fast.T))
			}
			require.Greater(t, hits, 32)
		})
	}
}

// TestTieBreak catches nondeterministic picks: a ray straight down through
// (10, 5), the midpoint of the box top face's diagonal, lies on the edge two
// triangles share and returns the lower triangle index.
func TestTieBreak(t *testing.T) {
	m := prepared(t, "box")[0]
	var top []int
	for tri := range len(m.Indices) / 3 {
		onTop := true
		for k := range 3 {
			v := int(m.Indices[3*tri+k])
			onTop = onTop && float64(m.Positions[3*v+2])+m.Origin.Z == 5
		}
		if onTop {
			top = append(top, tri)
		}
	}
	require.Len(t, top, 2)
	ix := pick.NewIndex([]*meshprep.Mesh{m})
	r := scene.Ray{Origin: r3.Vec{X: 10, Y: 5, Z: 64}, Dir: r3.Vec{X: 0, Y: 0, Z: -1}}
	for range 3 {
		hit, ok := ix.Ray(r, nil)
		require.True(t, ok)
		require.Equal(t, min(top[0], top[1]), hit.Triangle)
		require.Equal(t, 59.0, hit.T)
	}
	brute, ok := ix.RayBrute(r, nil)
	require.True(t, ok)
	require.Equal(t, min(top[0], top[1]), brute.Triangle)
}

// TestRayRejectsNonFinite catches NaN hits: a ray with a non-finite part, or
// a zero direction, hits nothing.
func TestRayRejectsNonFinite(t *testing.T) {
	ix := pick.NewIndex(prepared(t, "box"))
	nan, inf := math.NaN(), math.Inf(1)
	for _, r := range []scene.Ray{
		{Origin: r3.Vec{X: nan, Y: 5, Z: 64}, Dir: r3.Vec{X: 0, Y: 0, Z: -1}},
		{Origin: r3.Vec{X: 10, Y: 5, Z: 64}, Dir: r3.Vec{X: 0, Y: 0, Z: -inf}},
		{Origin: r3.Vec{X: 10, Y: 5, Z: 64}, Dir: r3.Vec{X: 0, Y: 0, Z: 0}},
	} {
		_, ok := ix.Ray(r, nil)
		require.False(t, ok)
	}
}

// fuzzRay decodes a ray from 48 bytes, taking the floats bit for bit.
func fuzzRay(data []byte) (scene.Ray, bool) {
	if len(data) < 48 {
		return scene.Ray{Origin: r3.Vec{X: 0, Y: 0, Z: 0}, Dir: r3.Vec{X: 0, Y: 0, Z: 0}}, false
	}
	f := func(i int) float64 { return math.Float64frombits(binary.LittleEndian.Uint64(data[8*i:])) }
	return scene.Ray{Origin: r3.Vec{X: f(0), Y: f(1), Z: f(2)}, Dir: r3.Vec{X: f(3), Y: f(4), Z: f(5)}}, true
}

func rayBytes(o, d r3.Vec) []byte {
	b := make([]byte, 48)
	for i, v := range [6]float64{o.X, o.Y, o.Z, d.X, d.Y, d.Z} {
		binary.LittleEndian.PutUint64(b[8*i:], math.Float64bits(v))
	}
	return b
}

// FuzzPick catches NaN hits and panics: for any ray, including NaN and
// infinite parts, the BVH and the brute-force search agree, and any hit
// distance is finite and at least zero.
func FuzzPick(f *testing.F) {
	f.Add(rayBytes(r3.Vec{X: 10, Y: 5, Z: 64}, r3.Vec{X: 0, Y: 0, Z: -1}))
	f.Add(rayBytes(r3.Vec{X: math.NaN(), Y: 5, Z: 64}, r3.Vec{X: 0, Y: 0, Z: -1}))
	f.Add(rayBytes(r3.Vec{X: 1e300, Y: -1e300, Z: 1e300}, r3.Vec{X: -1, Y: 1, Z: -1}))
	f.Add(rayBytes(r3.Vec{X: 10, Y: 5, Z: 64}, r3.Vec{X: math.Inf(1), Y: 0, Z: -1}))
	ix := pick.NewIndex(prepared(f, "plate-hole", "sheet-open"))
	f.Fuzz(func(t *testing.T, data []byte) {
		r, ok := fuzzRay(data)
		if !ok {
			return
		}
		fast, okFast := ix.Ray(r, nil)
		slow, okSlow := ix.RayBrute(r, nil)
		require.Equal(t, okSlow, okFast)
		if !okFast {
			return
		}
		require.False(t, math.IsNaN(fast.T) || math.IsInf(fast.T, 0))
		require.GreaterOrEqual(t, fast.T, 0.0)
		require.Equal(t, slow.Triangle, fast.Triangle)
		require.Equal(t, slow.Body, fast.Body)
	})
}

// TestRayClip catches a clipped-away surface being hit: with the plane keeping
// z <= 2.5 the downward ray over the box passes the clipped top face and meets
// the bottom face from inside, 64 mm along, flagged as a back hit; unclipped it
// meets the top face from outside; a plane keeping everything changes nothing.
func TestRayClip(t *testing.T) {
	ix := pick.NewIndex(prepared(t, "box"))
	r := rayAt(t, 128.5, 64.5)

	hit, ok := ix.RayClip(r, nil, &pick.Clip{Normal: r3.Vec{X: 0, Y: 0, Z: -1}, D: -2.5})
	require.True(t, ok)
	require.Equal(t, 64.0, hit.T)
	require.Equal(t, 0.0, hit.Point.Z)
	require.True(t, hit.Back)

	hit, ok = ix.Ray(r, nil)
	require.True(t, ok)
	require.Equal(t, 59.0, hit.T)
	require.False(t, hit.Back)

	hit, ok = ix.RayClip(r, nil, &pick.Clip{Normal: r3.Vec{X: 0, Y: 0, Z: -1}, D: 100})
	require.False(t, ok, "a plane that keeps nothing hits nothing")
	hit, ok = ix.RayClip(r, nil, &pick.Clip{Normal: r3.Vec{X: 0, Y: 0, Z: -1}, D: -100})
	require.True(t, ok)
	require.Equal(t, 59.0, hit.T)
	require.True(t, pick.Clip{Normal: r3.Vec{X: 0, Y: 0, Z: 1}, D: 2}.Keeps(r3.Vec{X: 0, Y: 0, Z: 2}), "the plane itself is kept")
}

// TestDifferentialPickClipped catches acceleration bugs under a clip: over 256
// rays the BVH and the brute-force search agree on body, triangle, back flag
// and distance when part of the fixture is cut away.
func TestDifferentialPickClipped(t *testing.T) {
	for _, name := range []string{"plate-hole", "cylinder-rotated", "cavity"} {
		t.Run(name, func(t *testing.T) {
			m := prepared(t, name)
			ix := pick.NewIndex(m)
			clip := &pick.Clip{Normal: r3.Vec{X: 0, Y: 0, Z: -1}, D: -m[0].Origin.Z}
			rng := rand.New(rand.NewPCG(5, 6))
			hits := 0
			for range 256 {
				ext := m[0].Max.Sub(m[0].Min)
				from := m[0].Origin.Add(r3.Vec{X: rng.Float64() - 0.5, Y: rng.Float64() - 0.5, Z: rng.Float64() - 0.5}.Scale(4 * ext.Len()))
				aim := m[0].Min.Add(r3.Vec{X: rng.Float64() * ext.X, Y: rng.Float64() * ext.Y, Z: rng.Float64() * ext.Z})
				dir, ok := aim.Sub(from).Normalize()
				if !ok {
					continue
				}
				r := scene.Ray{Origin: from, Dir: dir}
				fast, okFast := ix.RayClip(r, nil, clip)
				slow, okSlow := ix.RayBruteClip(r, nil, clip)
				require.Equal(t, okSlow, okFast)
				if !okFast {
					continue
				}
				hits++
				require.Equal(t, slow.Triangle, fast.Triangle)
				require.Equal(t, slow.Back, fast.Back)
				require.Equal(t, math.Float64bits(slow.T), math.Float64bits(fast.T))
				require.True(t, clip.Keeps(fast.Point) || clip.Normal.Dot(fast.Point)-clip.D > -vtest.Bound(100, 16))
			}
			require.Greater(t, hits, 16)
		})
	}
}
