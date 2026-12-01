package measure_test

import (
	"bytes"
	"math"
	"slices"
	"testing"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/fixture"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/measure"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/stretchr/testify/require"
)

// TestReceivedRoundedBox catches face areas and edge lengths read from the
// tessellation: at a 0.5 mm chord the 20 x 10 x 5 box with four 2 mm fillets
// along X reads, from decad's closed forms, the planes 120, 120, 20 and 20
// mm², the two end faces 34 + 4 pi, the four fillets 20 pi, the 24 edges 20
// (eight), 6 (four), 1 (four) and pi (eight) mm, each within decad's bound plus
// the rounding of the expected value. The faces add up to the body's area
// 2 * 120 + 2 * 20 + 2 (34 + 4 pi) + 4 * 20 pi.
func TestReceivedRoundedBox(t *testing.T) {
	lim := load.DefaultLimits()
	lim.ChordMM = 0.5
	bodies, err := load.Decode(t.Context(), bytes.NewReader(fixture.Wire(t, "rounded-box")), lim)
	require.NoError(t, err)
	id := bodies[0].Identity
	require.NotNil(t, id)

	var planes, round []float64
	total := 0.0
	for _, f := range id.Faces {
		q, err := measure.ReceivedFaceArea(t.Context(), f)
		require.NoError(t, err)
		require.Less(t, q.Bound, 1e-9)
		total += q.Value
		if f.Kind() == decad.KindPlane {
			planes = append(planes, q.Value)
			continue
		}
		round = append(round, q.Value)
	}
	slices.Sort(planes)
	end := 34 + 4*math.Pi
	for i, want := range []float64{20, 20, end, end, 120, 120} {
		require.InDelta(t, want, planes[i], vtest.Bound(want, 8))
	}
	require.Len(t, round, 4)
	for _, v := range round {
		require.InDelta(t, 20*math.Pi, v, vtest.Bound(20*math.Pi, 8))
	}
	require.InDelta(t, 2*120+2*20+2*end+4*20*math.Pi, total, vtest.Bound(400, 32))

	var lines, arcs []float64
	for _, e := range id.Edges {
		q, err := measure.ReceivedEdgeLength(t.Context(), e)
		require.NoError(t, err)
		if math.Abs(q.Value-math.Pi) < 1e-6 {
			arcs = append(arcs, q.Value)
			continue
		}
		lines = append(lines, q.Value)
	}
	slices.Sort(lines)
	require.Len(t, arcs, 8)
	require.Equal(t, []float64{1, 1, 1, 1, 6, 6, 6, 6, 20, 20, 20, 20, 20, 20, 20, 20}, lines)
}

// TestReceivedChordFree catches a reading that follows the chord: a cylinder
// face of the plate with a hole: the bore of radius 5 and
// height 4 is 2 pi * 5 * 4 = 40 pi mm², the same at 2 mm and at 0.05 mm.
func TestReceivedChordFree(t *testing.T) {
	var readings []float64
	for _, chord := range []float64{2, 0.05} {
		lim := load.DefaultLimits()
		lim.ChordMM = chord
		bodies, err := load.Decode(t.Context(), bytes.NewReader(fixture.Wire(t, "plate-hole")), lim)
		require.NoError(t, err)
		for _, f := range bodies[0].Identity.Faces {
			if f.Kind() != decad.KindCylinder {
				continue
			}
			q, err := measure.ReceivedFaceArea(t.Context(), f)
			require.NoError(t, err)
			readings = append(readings, q.Value)
		}
	}
	require.Len(t, readings, 2)
	for _, v := range readings {
		require.InDelta(t, 40*math.Pi, v, vtest.Bound(40*math.Pi, 8))
	}
}

// TestSurfaceName catches a kind shown under another name.
func TestSurfaceName(t *testing.T) {
	want := map[decad.SurfaceKind]string{
		decad.KindPlane: "plane", decad.KindCylinder: "cylinder", decad.KindCone: "cone", decad.KindSphere: "sphere",
		decad.KindTorus: "torus", decad.KindNURBS: "nurbs", decad.KindFaceted: "faceted", decad.SurfaceKind(99): "unknown",
	}
	for k, name := range want {
		require.Equal(t, name, measure.SurfaceName(k))
	}
}
