package scene_test

import (
	"math"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

var zero = r3.Vec{X: 0, Y: 0, Z: 0}

// TestExplodeOffsets catches wrong explode maths: a body moves by factor times
// its centre's displacement from the scene centre (radial), or by the part of
// it along the chosen axis; a body at the centre stays. Every input is a small
// integer or dyadic fraction, so the products are exact in binary64.
func TestExplodeOffsets(t *testing.T) {
	centres := []r3.Vec{{X: 10, Y: 5, Z: 2.5}, {X: 20, Y: 15, Z: 2}, {X: 30, Y: 25, Z: 4}}
	centre := r3.Vec{X: 20, Y: 15, Z: 2.5}
	xAxis := r3.Vec{X: 1, Y: 0, Z: 0}
	zeroAxis := r3.Vec{X: 0, Y: 0, Z: 0}
	scaledX := r3.Vec{X: 4, Y: 0, Z: 0}

	for name, tc := range map[string]struct {
		factor float64
		axis   *r3.Vec
		want   []r3.Vec
	}{
		"factor zero": {0, nil, []r3.Vec{zero, zero, zero}},
		"radial 1": {1, nil, []r3.Vec{
			{X: -10, Y: -10, Z: 0}, {X: 0, Y: 0, Z: -0.5}, {X: 10, Y: 10, Z: 1.5},
		}},
		"radial 1/2": {0.5, nil, []r3.Vec{
			{X: -5, Y: -5, Z: 0}, {X: 0, Y: 0, Z: -0.25}, {X: 5, Y: 5, Z: 0.75},
		}},
		"x axis 2":            {2, &xAxis, []r3.Vec{{X: -20, Y: 0, Z: 0}, zero, {X: 20, Y: 0, Z: 0}}},
		"x axis not unit":     {2, &scaledX, []r3.Vec{{X: -20, Y: 0, Z: 0}, zero, {X: 20, Y: 0, Z: 0}}},
		"zero axis":           {2, &zeroAxis, []r3.Vec{zero, zero, zero}},
		"factor over the max": {100, &xAxis, []r3.Vec{{X: -40, Y: 0, Z: 0}, zero, {X: 40, Y: 0, Z: 0}}},
		"negative factor":     {-1, nil, []r3.Vec{zero, zero, zero}},
		"NaN factor":          {math.NaN(), nil, []r3.Vec{zero, zero, zero}},
		"infinite factor":     {math.Inf(1), nil, []r3.Vec{zero, zero, zero}},
	} {
		require.Equal(t, tc.want, scene.ExplodeOffsets(centres, centre, tc.factor, tc.axis), name)
	}

	require.Empty(t, scene.ExplodeOffsets(nil, centre, 1, nil))
	got := scene.ExplodeOffsets([]r3.Vec{{X: math.NaN(), Y: 0, Z: 0}}, centre, 1, nil)
	require.Equal(t, []r3.Vec{zero}, got, "a non-finite centre does not move")
}

// TestExplodeKeepsCentre catches an offset set that drifts the scene: with the
// scene centre at the mean of the body centres, the offsets sum to zero for
// every radial factor.
func TestExplodeKeepsCentre(t *testing.T) {
	centres := []r3.Vec{{X: 0, Y: 0, Z: 0}, {X: 8, Y: 4, Z: 2}, {X: 16, Y: 8, Z: 4}}
	mean := r3.Vec{X: 8, Y: 4, Z: 2}
	for _, f := range []float64{0.25, 1, 3} {
		var sum r3.Vec
		for _, o := range scene.ExplodeOffsets(centres, mean, f, nil) {
			sum = sum.Add(o)
		}
		require.Equal(t, zero, sum, "factor %v", f)
	}
}
