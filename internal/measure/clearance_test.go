package measure_test

import (
	"context"
	"math"
	"testing"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/measure"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// cuboid returns the axis-aligned mesh body with corners lo and hi, with the
// vertex order and winding of cubeTris.
func cuboid(t testing.TB, lo, hi r3.Vec) *decad.MeshBody {
	t.Helper()
	var vs []r3.Vec
	for i := range 8 {
		p := lo
		if i&1 != 0 {
			p.X = hi.X
		}
		if i>>1&1 != 0 {
			p.Y = hi.Y
		}
		if i>>2&1 != 0 {
			p.Z = hi.Z
		}
		vs = append(vs, p)
	}
	m, err := decad.NewMeshBody(t.Context(), vs, cubeTris())
	require.NoError(t, err)
	return m
}

// tetrahedron returns the tetrahedron on the origin and the three unit points,
// moved by d, wound outward.
func tetrahedron(t testing.TB, d r3.Vec) *decad.MeshBody {
	t.Helper()
	vs := []r3.Vec{
		d, d.Add(r3.Vec{X: 1, Y: 0, Z: 0}), d.Add(r3.Vec{X: 0, Y: 1, Z: 0}), d.Add(r3.Vec{X: 0, Y: 0, Z: 1}),
	}
	m, err := decad.NewMeshBody(t.Context(), vs, [][3]int{{0, 2, 1}, {0, 1, 3}, {0, 3, 2}, {1, 2, 3}})
	require.NoError(t, err)
	return m
}

// TestBodyClearance catches a wrong distance or witness: the 2 mm cube at the
// origin against cubes placed by hand. A cube 3 mm clear along X is 3 mm away
// with the witnesses on the facing planes at the lexicographically smallest
// point, (2, 0, 0) and (5, 0, 0). A cube diagonal in X and Y, 3 mm each way, is
// 3 sqrt 2 away from the corner edge (2, 2, z) to (5, 5, z) at z = 0. A cube
// overlapping by 1 mm, and the same cube, are at distance 0 with one witness
// point; a cube inside the first is 0 too, as the region overlaps.
func TestBodyClearance(t *testing.T) {
	zero := r3.Vec{X: 0, Y: 0, Z: 0}
	a := cuboid(t, zero, r3.Vec{X: 2, Y: 2, Z: 2})
	cases := []struct {
		name     string
		other    *decad.MeshBody
		distance float64
		pa, pb   *r3.Vec
	}{
		{"along x", cuboid(t, r3.Vec{X: 5, Y: 0, Z: 0}, r3.Vec{X: 7, Y: 2, Z: 2}), 3, &r3.Vec{X: 2, Y: 0, Z: 0}, &r3.Vec{X: 5, Y: 0, Z: 0}},
		{"diagonal", cuboid(t, r3.Vec{X: 5, Y: 5, Z: 0}, r3.Vec{X: 7, Y: 7, Z: 2}), 3 * math.Sqrt2,
			&r3.Vec{X: 2, Y: 2, Z: 0}, &r3.Vec{X: 5, Y: 5, Z: 0}},
		{"overlap", cuboid(t, r3.Vec{X: 1, Y: 1, Z: 1}, r3.Vec{X: 3, Y: 3, Z: 3}), 0, nil, nil},
		{"same", a, 0, nil, nil},
		{"inside", cuboid(t, r3.Vec{X: 0.5, Y: 0.5, Z: 0.5}, r3.Vec{X: 1.5, Y: 1.5, Z: 1.5}), 0, nil, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := measure.BodyClearance(t.Context(), a, c.other)
			require.NoError(t, err)
			require.InDelta(t, c.distance, got.Distance.Value, slack(got.Distance.Bound, vtest.Bound(c.distance+1, 8)))
			if c.pa != nil {
				require.Equal(t, *c.pa, got.A)
				require.Equal(t, *c.pb, got.B)
				require.Zero(t, got.OffSurface)
				return
			}
			require.Equal(t, got.A, got.B)
		})
	}
}

// TestBodyClearanceOffSurface catches a rounded witness presented as exact: the
// unit tetrahedron on the origin and the same moved by (1, 1, 1). The corner
// (1, 1, 1) of the second is nearest the first's slanted face x + y + z = 1, at
// 2 / sqrt 3 from its foot (1/3, 1/3, 1/3), which no float holds, so the
// witness on the first is that point to within rounding and OffSurface is set.
func TestBodyClearanceOffSurface(t *testing.T) {
	a := tetrahedron(t, r3.Vec{X: 0, Y: 0, Z: 0})
	b := tetrahedron(t, r3.Vec{X: 1, Y: 1, Z: 1})
	got, err := measure.BodyClearance(t.Context(), a, b)
	require.NoError(t, err)
	require.InDelta(t, 2/math.Sqrt(3), got.Distance.Value, slack(got.Distance.Bound, vtest.Bound(2, 8)))
	third := 1.0 / 3
	require.InDelta(t, third, got.A.X, slack(got.OffSurface, vtest.Bound(1, 8)))
	require.InDelta(t, third, got.A.Y, slack(got.OffSurface, vtest.Bound(1, 8)))
	require.InDelta(t, third, got.A.Z, slack(got.OffSurface, vtest.Bound(1, 8)))
	require.Equal(t, r3.Vec{X: 1, Y: 1, Z: 1}, got.B)
	require.Positive(t, got.OffSurface)
}

// TestBodyClearanceRefusals catches a clearance read of something that is not
// a closed solid or with a cancelled context: an open sheet is decad.ErrNotSolid
// and a cancelled context is its error.
func TestBodyClearanceRefusals(t *testing.T) {
	a := cuboid(t, r3.Vec{X: 0, Y: 0, Z: 0}, r3.Vec{X: 2, Y: 2, Z: 2})
	sheet, err := decad.NewMeshBody(t.Context(), []r3.Vec{{X: 5, Y: 0, Z: 0}, {X: 6, Y: 0, Z: 0}, {X: 5, Y: 1, Z: 0}},
		[][3]int{{0, 1, 2}})
	require.NoError(t, err)
	_, err = measure.BodyClearance(t.Context(), a, sheet)
	require.ErrorIs(t, err, decad.ErrNotSolid)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = measure.BodyClearance(ctx, a, a)
	require.ErrorIs(t, err, context.Canceled)
}
