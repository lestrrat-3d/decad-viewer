package session_test

import (
	"bytes"
	"math"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/fixture"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/decad-viewer/internal/session"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/stretchr/testify/require"
)

// roundedTopDown returns the rounded box in the top-down camera of
// boxTopDown: pixel (px, py) is the world point ((px - 128) / 8, (64 - py) / 8).
func roundedTopDown(t testing.TB) *session.Session {
	t.Helper()
	bodies, err := load.Decode(t.Context(), bytes.NewReader(fixture.Wire(t, "rounded-box")), load.DefaultLimits())
	require.NoError(t, err)
	s := session.New()
	s.SetViewport(scene.Viewport{Width: 256, Height: 128})
	require.NoError(t, s.Load(t.Context(), bodies, []string{"rounded"}))
	s.SetCamera(orthoTopDown())
	return s
}

// TestFilletFaceReading catches a face read from the crease angle or the
// tessellation: from above, pixel (192, 60) is the world point (8, 0.5) on the
// 2 mm fillet along the near top edge. The click selects that fillet alone, as
// a cylinder face; its area is decad's closed form (pi/2) * 2 * 20 = 20 pi mm²
// from the received surface, with decad's bound, where the tessellation's area
// is under it. The crease angle merges the fillet into the top plane.
func TestFilletFaceReading(t *testing.T) {
	s := roundedTopDown(t)
	require.True(t, clickPixel(s, 192, 60, noMods))
	sel := s.Selection()
	require.Len(t, sel, 1)
	require.Equal(t, session.KindFace, sel[0].Kind)
	st := s.State()
	require.Equal(t, "rounded: face "+itoa(sel[0].Index+1)+" (cylinder)", st.Selection[0].Label)

	area := st.Readouts[0].Rows[0]
	require.Equal(t, "area", area.Name)
	require.Equal(t, "decad", area.Source)
	require.InDelta(t, 20*math.Pi, area.Value, vtest.Bound(20*math.Pi, 8))
	require.Less(t, area.Bound, 1e-9)

	// The tessellation's polygon area is the same face's triangles, under the true value.
	tris := 0
	for _, f := range s.Bodies()[0].Mesh.TriFace {
		if int(f) == sel[0].Index {
			tris++
		}
	}
	require.Positive(t, tris)
	require.Less(t, tris, len(s.Bodies()[0].Mesh.TriFace)/2, "the fillet is one face, not the merged surface")
}

// TestTangentEdgeReading catches an edge found by crease angle: the line where
// the top plane meets the fillet is tangent, so the crease angle finds no edge
// there, but it is a decad edge. From above, pixel (192, 48) is the world
// point (8, 2) on that line; the click selects an edge whose length is decad's
// exact 20 mm.
func TestTangentEdgeReading(t *testing.T) {
	s := roundedTopDown(t)
	require.True(t, clickPixel(s, 192, 48, noMods))
	sel := s.Selection()
	require.Len(t, sel, 1)
	require.Equal(t, session.KindEdge, sel[0].Kind)
	length := s.State().Readouts[0].Rows[0]
	require.Equal(t, "length", length.Name)
	require.Equal(t, "decad", length.Source)
	require.Equal(t, 20.0, length.Value)
	require.Zero(t, length.Bound)
}

// TestArcEdgeReading catches an arc edge measured by its polyline: the end
// arc of a fillet is a quarter circle of radius 2, length pi, which the
// tessellation's polyline at a 0.1 mm chord is under.
func TestArcEdgeReading(t *testing.T) {
	s := roundedTopDown(t)
	// From above the end arc at x = 0 projects onto the line x = 0, as does
	// the whole end face; pixel (128, 56) is (0, 1) on the arc between the
	// top plane's end edge and the fillet's.
	s.SetPickMode(session.PickEdge)
	require.True(t, clickPixel(s, 128, 56, noMods))
	sel := s.Selection()
	require.Len(t, sel, 1)
	length := s.State().Readouts[0].Rows[0]
	require.Equal(t, "decad", length.Source)
	require.InDelta(t, math.Pi, length.Value, vtest.Bound(math.Pi, 8))
}
