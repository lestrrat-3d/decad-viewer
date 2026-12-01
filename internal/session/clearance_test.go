package session_test

import (
	"bytes"
	"testing"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/fixture"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/decad-viewer/internal/session"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// twoCubes returns a session of the 2 mm cube at the origin and the 2 mm cube
// at (5, 0, 0), seen top-down: 8 px per mm, pixel (px, py) of the 256 x 128
// viewport is the world point (x0 + (px - 128) / 8, 1 + (64 - py) / 8), with
// the frame centred on (4, 1).
func twoCubes(t testing.TB) *session.Session {
	t.Helper()
	tris := [][3]int{
		{0, 2, 1}, {1, 2, 3}, {4, 5, 6}, {5, 7, 6}, {0, 1, 4}, {1, 5, 4},
		{2, 6, 3}, {3, 6, 7}, {0, 4, 2}, {2, 4, 6}, {1, 3, 5}, {3, 7, 5},
	}
	cube := func(x0 float64) load.Body {
		var vs []r3.Vec
		for i := range 8 {
			vs = append(vs, r3.Vec{X: x0 + float64(i&1)*2, Y: float64(i>>1&1) * 2, Z: float64(i>>2&1) * 2})
		}
		m, err := decad.NewMeshBody(t.Context(), vs, tris)
		require.NoError(t, err)
		return load.Body{Mesh: m, Sheet: false, Magic: "TEST", ChordMM: 0, SenderBound: load.SenderBound{Present: false, MM: 0},
			Name: "", Color: nil, Identity: nil}
	}
	s := session.New()
	s.SetViewport(scene.Viewport{Width: 256, Height: 128})
	require.NoError(t, s.Load(t.Context(), []load.Body{cube(0), cube(5)}, []string{"left", "right"}))
	s.SetCamera(scene.Camera{
		Projection: scene.Orthographic,
		Eye:        r3.Vec{X: 4, Y: 1, Z: 16}, Target: r3.Vec{X: 4, Y: 1, Z: 0}, Up: r3.Vec{X: 0, Y: 1, Z: 0},
		HalfHeight: 8, FovY: 0, Near: 1, Far: 33,
	})
	return s
}

func clearanceReadout(t testing.TB, s *session.Session) (session.Readout, bool) {
	t.Helper()
	for _, r := range s.State().Readouts {
		if len(r.Title) >= 9 && r.Title[:9] == "clearance" {
			return r, true
		}
	}
	return session.Readout{Title: "", Rows: nil}, false
}

// TestClearanceOfSelectedBodies catches a body distance taken from clicked
// points or from the wrong pair: with both cubes selected as bodies the readout
// is decad's clearance, 3 mm with decad's bound, and the witnesses are
// (2, 0, 0) and (5, 0, 0), the lexicographically smallest on the facing
// planes; one body selected gives none; the segment between the witnesses is
// drawn in its own overlay call.
func TestClearanceOfSelectedBodies(t *testing.T) {
	s := twoCubes(t)
	s.SetPickMode(session.PickBody)
	require.True(t, clickAt(t, s, r3.Vec{X: 1, Y: 1, Z: 2}, noMods))
	_, ok := clearanceReadout(t, s)
	require.False(t, ok, "one body has no clearance")
	require.True(t, clickAt(t, s, r3.Vec{X: 6, Y: 1, Z: 2}, ctrlMods))

	r, ok := clearanceReadout(t, s)
	require.True(t, ok)
	require.Equal(t, "clearance: left ↔ right", r.Title)
	d := row(t, r, "distance")
	require.Equal(t, "decad", d.Source)
	require.Equal(t, "mm", d.Unit)
	require.InDelta(t, 3, d.Value, vtest.Bound(3, 8))
	for name, want := range map[string]float64{"a x": 2, "a y": 0, "a z": 0, "b x": 5, "b y": 0, "b z": 0} {
		require.InDelta(t, want, row(t, r, name).Value, vtest.Bound(5, 8), name)
	}
	for _, r := range r.Rows {
		require.NotEqual(t, "off surface", r.Name, "exact witnesses have no rounding")
	}

	overlays := s.Frame().Passes[2].Calls
	found := false
	for _, c := range overlays {
		if c.Item == -1 && c.Uniforms.Color == [4]float32{0.25, 0.9, 0.9, 1} {
			found = true
			require.Equal(t, 7*6, c.Count, "two markers of three segments and the closest-point segment")
		}
	}
	require.True(t, found, "closest-point segment drawn")
}

// TestClearanceOfDistancePoints catches the distance tool and the body
// clearance disagreeing about what they measure: two points on different
// bodies give the point distance, from the clicked points, and the body
// clearance, from decad; two points on one body give no clearance.
func TestClearanceOfDistancePoints(t *testing.T) {
	s := twoCubes(t)
	require.True(t, s.Key(session.KeyEvent{Key: "d", Mods: noMods}))
	require.True(t, clickAt(t, s, r3.Vec{X: 1, Y: 1, Z: 2}, noMods))
	require.True(t, clickAt(t, s, r3.Vec{X: 6, Y: 1, Z: 2}, noMods))
	pts := readout(t, s, "distance")
	require.InDelta(t, 5, row(t, pts, "distance").Value, vtest.Bound(5, 8))
	require.Equal(t, "points", row(t, pts, "distance").Source)
	r, ok := clearanceReadout(t, s)
	require.True(t, ok)
	require.InDelta(t, 3, row(t, r, "distance").Value, vtest.Bound(3, 8))

	require.True(t, clickAt(t, s, r3.Vec{X: 1, Y: 1, Z: 2}, noMods))
	require.True(t, clickAt(t, s, r3.Vec{X: 1.5, Y: 0.5, Z: 2}, noMods))
	_, ok = clearanceReadout(t, s)
	require.False(t, ok, "both points on one body")
}

// TestClearanceHidesAndExplodes catches a clearance shown for a hidden body or
// drawn at the assembled place of an exploded scene: hiding a body removes the
// readout, and the exploded view keeps the readout of the assembled bodies but
// draws no segment.
func TestClearanceHidesAndExplodes(t *testing.T) {
	s := twoCubes(t)
	s.SetPickMode(session.PickBody)
	clickAt(t, s, r3.Vec{X: 1, Y: 1, Z: 2}, noMods)
	clickAt(t, s, r3.Vec{X: 6, Y: 1, Z: 2}, ctrlMods)
	_, ok := clearanceReadout(t, s)
	require.True(t, ok)
	segment := func() int {
		n := 0
		for _, c := range s.Frame().Passes[2].Calls {
			if c.Item == -1 {
				n++
			}
		}
		return n
	}
	require.Equal(t, 1, segment())

	_, err := s.Command("explode", "1")
	require.NoError(t, err)
	_, ok = clearanceReadout(t, s)
	require.True(t, ok)
	require.Equal(t, 0, segment())
	_, err = s.Command("explode", "0")
	require.NoError(t, err)

	_, err = s.Command("body-visible", "1 0")
	require.NoError(t, err)
	_, ok = clearanceReadout(t, s)
	require.False(t, ok, "a hidden body has no clearance")
	_, err = s.Command("body-visible", "1 1")
	require.NoError(t, err)
	_, ok = clearanceReadout(t, s)
	require.True(t, ok)
}

// TestClearanceOfAssemblyBlocks catches a clearance that fails on bodies from
// the real producer: in the STEP assembly the blocks are the 20 x 10 x 5 box
// placed at (0, 0, 4) and (20, 20, 4), so block-left spans x 0..20, y 0..10
// and block-right x 20..40, y 20..30, both z 4..9. They are 10 mm apart along Y
// and touch in x only at x = 20, so the witnesses are (20, 10, 4) on the left
// and (20, 20, 4) on the right.
func TestClearanceOfAssemblyBlocks(t *testing.T) {
	bodies, err := load.Decode(t.Context(), bytes.NewReader(fixture.AssemblySTEP(t)), load.DefaultLimits())
	require.NoError(t, err)
	s := session.New()
	s.SetViewport(scene.Viewport{Width: 256, Height: 128})
	require.NoError(t, s.Load(t.Context(), bodies, nil))
	s.SetPickMode(session.PickBody)
	require.True(t, clickAt(t, s, r3.Vec{X: 10, Y: 5, Z: 9}, noMods))
	require.True(t, clickAt(t, s, r3.Vec{X: 30, Y: 25, Z: 9}, ctrlMods))
	r, ok := clearanceReadout(t, s)
	require.True(t, ok)
	require.Equal(t, "clearance: block-left ↔ block-right", r.Title)
	require.InDelta(t, 10, row(t, r, "distance").Value, vtest.Bound(10, 16))
	for name, want := range map[string]float64{"a x": 20, "a y": 10, "a z": 4, "b x": 20, "b y": 20, "b z": 4} {
		require.InDelta(t, want, row(t, r, name).Value, vtest.Bound(20, 16), name)
	}
}
