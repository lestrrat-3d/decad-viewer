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

// TestRotatedCylinderMass catches missing centre or inertia readings for a
// rotated cylinder at the default chord and at 0.06 mm.
func TestRotatedCylinderMass(t *testing.T) {
	for _, chord := range []float64{load.DefaultLimits().ChordMM, 0.06} {
		lim := load.DefaultLimits()
		lim.ChordMM = chord
		bodies, err := load.Decode(t.Context(), bytes.NewReader(fixture.Wire(t, "cylinder-rotated")), lim)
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
		require.InEpsilon(t, math.Pi*6*6*30/1000, mass.Value, massTolerance(0, 4*chord/6))
		centre := fixture.CylinderRotation(t).Apply(r3.Vec{X: 0, Y: 0, Z: 15})
		for name, want := range map[string]float64{"centre x": centre.X, "centre y": centre.Y, "centre z": centre.Z} {
			reading := row(t, body, name)
			require.Equal(t, "decad", reading.Source)
			require.InDelta(t, want, reading.Value, massTolerance(reading.Bound, vtest.Bound(30, 64)), name)
		}
		axis := fixture.CylinderRotation(t).Apply(r3.Vec{X: 0, Y: 0, Z: 1})
		idealMass := math.Pi * 6 * 6 * 30 / 1000
		transverse, axial := idealMass*(3*6*6+30*30)/12, idealMass*6*6/2
		for name, component := range map[string]float64{"inertia xx": axis.X, "inertia yy": axis.Y, "inertia zz": axis.Z} {
			reading := row(t, body, name)
			require.Equal(t, "decad", reading.Source)
			want := transverse + (axial-transverse)*component*component
			require.InDelta(t, want, reading.Value, massTolerance(reading.Bound, math.Abs(want)*4*chord/6), name)
		}
	}
}

func massTolerance(bound, approximation float64) float64 { return bound + approximation }
