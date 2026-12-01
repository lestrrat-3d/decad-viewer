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
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// TestMassRowsFromDecad catches mass, centre and inertia read from the session's
// own sums or at the wrong density: the box selected as a body reads, from decad
// with its bound, a mass of rho V / 1000 g, the centre (10, 5, 2.5) and the
// inertia of a cuboid, rho V / 12000 (b² + c²) g·mm², at 1 and at 7.85 g/cm³,
// and the mixed entries are zero.
func TestMassRowsFromDecad(t *testing.T) {
	s := newBoxSession(t)
	s.SetPickMode(session.PickBody)
	clickAt(t, s, r3.Vec{X: 10, Y: 5, Z: 5}, noMods)
	for _, rho := range []float64{1, 7.85} {
		_, err := s.Command("density", itoaFloat(rho))
		require.NoError(t, err)
		body := s.State().Readouts[0]
		k := rho * 1000 / 1000 / 12
		for name, want := range map[string]float64{
			"mass": rho, "centre x": 10, "centre y": 5, "centre z": 2.5,
			"inertia xx": k * (10*10 + 5*5), "inertia yy": k * (20*20 + 5*5), "inertia zz": k * (20*20 + 10*10),
			"inertia xy": 0, "inertia xz": 0, "inertia yz": 0,
		} {
			r := row(t, body, name)
			require.Equal(t, "decad", r.Source, name)
			require.InDelta(t, want, r.Value, vtest.Bound(k*500, 64), name)
		}
		require.Equal(t, "g·mm²", row(t, body, "inertia xx").Unit)
	}
}

func itoaFloat(v float64) string {
	if v == 1 {
		return "1"
	}
	return "7.85"
}

// TestMassUnavailable catches a body whose moments decad cannot prove being
// shown with invented ones: the rotated cylinder at the viewer's default chord
// is a mesh decad's inertia proof refuses, so the readout keeps the mass of
// decad's volume (pi r² h rho / 1000 within the tessellation) and has a row
// saying centre and inertia are unavailable, and no centre or inertia rows.
func TestMassUnavailable(t *testing.T) {
	bodies, err := load.Decode(t.Context(), bytes.NewReader(fixture.Wire(t, "cylinder-rotated")), load.DefaultLimits())
	require.NoError(t, err)
	s := session.New()
	s.SetViewport(scene.Viewport{Width: 256, Height: 128})
	require.NoError(t, s.Load(t.Context(), bodies, []string{"cyl"}))
	s.SetPickMode(session.PickBody)
	clickAt(t, s, r3.Vec{X: 0, Y: 0, Z: 0}, noMods)
	require.Len(t, s.Selection(), 1)
	body := s.State().Readouts[0]
	mass := row(t, body, "mass")
	require.Equal(t, "decad", mass.Source)
	// The tessellation is inside the cylinder by at most 4 chord / r in relative terms.
	require.InEpsilon(t, math.Pi*6*6*30/1000, mass.Value, math.Abs(4*load.DefaultLimits().ChordMM/6))
	un := row(t, body, "centre and inertia unavailable")
	require.NotEmpty(t, un.Note)
	for _, r := range body.Rows {
		require.NotContains(t, r.Name, "inertia xx")
		require.NotEqual(t, "centre x", r.Name)
	}
}
