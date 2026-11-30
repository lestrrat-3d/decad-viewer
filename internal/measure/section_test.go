package measure_test

import (
	"context"
	"math"
	"testing"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/fixture"
	"github.com/lestrrat-3d/decad-viewer/internal/measure"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// shoelace returns the area and the length of the closed loops that segs chain
// end to end, summed over loops with their orientation. It is computed from the
// drawn points alone, so it checks decad's reading and the outline against each
// other. Orientation is taken in the plane's (u, v) axes.
func shoelace(segs [][2]r3.Vec, u, v int) (area, perimeter float64) {
	comp := func(p r3.Vec, a int) float64 { return [3]float64{p.X, p.Y, p.Z}[a] }
	for _, s := range segs {
		a, b := s[0], s[1]
		area += (comp(a, u)*comp(b, v) - comp(b, u)*comp(a, v)) / 2
		perimeter += b.Sub(a).Len()
	}
	return area, perimeter
}

// TestCutSectionBox catches a wrong plane (axis, offset or frame handedness) or
// a wrong unit: the 20 x 10 x 5 box cut at z = 2.5, x = 4 and y = 7 reads the
// areas and perimeters of its rectangles, exact, with one loop, one region and
// no hole, and the outline's points lie on the rectangle.
func TestCutSectionBox(t *testing.T) {
	m, _ := decoded(t, "box")
	for _, c := range []struct {
		axis               int
		offset             float64
		area, perimeter    float64
		ulo, uhi, vlo, vhi float64
	}{
		{2, 2.5, 200, 60, 0, 20, 0, 10},
		{0, 4, 50, 30, 0, 10, 0, 5},
		{1, 7, 100, 50, 0, 5, 0, 20},
	} {
		sec, err := measure.CutSection(t.Context(), m, c.axis, c.offset)
		require.NoError(t, err)
		require.Equal(t, c.area, sec.Area.Value, "axis %d", c.axis)
		require.Equal(t, c.perimeter, sec.Perimeter.Value, "axis %d", c.axis)
		require.Zero(t, sec.Area.Bound)
		require.Zero(t, sec.Perimeter.Bound)
		require.Equal(t, [3]int{1, 1, 0}, [3]int{sec.Loops, sec.Regions, sec.Holes})
		require.NoError(t, sec.RegionsErr)

		// The plane's in-plane axes are the next two axes, so the box's extent
		// along each is known.
		u, v := (c.axis+1)%3, (c.axis+2)%3
		lo := [3]float64{0, 0, 0}
		hi := [3]float64{20, 10, 5}
		require.Equal(t, [4]float64{c.ulo, c.uhi, c.vlo, c.vhi}, [4]float64{lo[u], hi[u], lo[v], hi[v]})
		for _, s := range sec.Segments {
			for _, p := range s {
				pc := [3]float64{p.X, p.Y, p.Z}
				require.InDelta(t, c.offset, pc[c.axis], vtest.Bound(100, 4))
				onEdge := pc[u] == lo[u] || pc[u] == hi[u] || pc[v] == lo[v] || pc[v] == hi[v]
				require.True(t, onEdge, "point %v is off the rectangle", p)
				require.GreaterOrEqual(t, pc[u], lo[u])
				require.LessOrEqual(t, pc[u], hi[u])
				require.GreaterOrEqual(t, pc[v], lo[v])
				require.LessOrEqual(t, pc[v], hi[v])
			}
		}
		area, perimeter := shoelace(sec.Segments, u, v)
		require.InDelta(t, c.area, area, vtest.Bound(1e4, 64))
		require.InDelta(t, c.perimeter, perimeter, vtest.Bound(1e4, 64))
	}
}

// TestCutSectionPlateHole catches a hole that adds its area or is missing from
// the outline: the 40 x 30 x 4 plate with a radius 5 hole cut at z = 2 reads
// 1200 minus the hole's polygon area and 140 plus its perimeter, with one
// region and one hole. The hole is the tessellated circle, so the readings
// fall between the polygon inscribed at the chord and the circle, and the
// shoelace area of the drawn loops equals decad's reading.
func TestCutSectionPlateHole(t *testing.T) {
	m, _ := decoded(t, "plate-hole")
	sec, err := measure.CutSection(t.Context(), m, 2, 2)
	require.NoError(t, err)
	require.Equal(t, [3]int{2, 1, 1}, [3]int{sec.Loops, sec.Regions, sec.Holes})

	const r = 5.0
	circleArea, circlePerimeter := math.Pi*r*r, 2*math.Pi*r
	// A cut across the facets' diagonals reaches chord midpoints, so the polygon
	// loses up to about 4 sagitta / r of the circle's area.
	deficit := 4 * fineChord / r
	require.GreaterOrEqual(t, sec.Area.Value, 1200-circleArea)
	require.LessOrEqual(t, sec.Area.Value, 1200-circleArea*(1-deficit))
	require.LessOrEqual(t, sec.Perimeter.Value, 140+circlePerimeter)
	require.GreaterOrEqual(t, sec.Perimeter.Value, 140+circlePerimeter*(1-deficit))

	area, perimeter := shoelace(sec.Segments, 0, 1)
	require.InDelta(t, sec.Area.Value, area, vtest.Bound(1e4, 64))
	require.InDelta(t, sec.Perimeter.Value, perimeter, vtest.Bound(1e4, 64))
	require.InDelta(t, sec.Area.Value, area, math.Max(sec.Area.Bound, vtest.Bound(1e4, 64)))

	// Every outline point is on the rectangle or on the hole's circle.
	nHole := 0
	for _, s := range sec.Segments {
		for _, p := range s {
			dist := math.Hypot(p.X-20, p.Y-15)
			onRect := p.X == 0 || p.X == 40 || p.Y == 0 || p.Y == 30
			onCircle := dist <= r+1e-9 && dist >= r-fineChord
			require.True(t, onRect || onCircle, "point %v is on neither the plate edge nor the hole", p)
			if onCircle {
				nHole++
			}
		}
	}
	require.Greater(t, nHole, 16, "the hole is drawn as a polygon of many points")

	// Above the plate nothing is cut.
	none, err := measure.CutSection(t.Context(), m, 2, 4.5)
	require.NoError(t, err)
	require.Zero(t, none.Area.Value)
	require.Zero(t, none.Perimeter.Value)
	require.Empty(t, none.Segments)
}

// ellipsePerimeter integrates the perimeter of the ellipse with semi-axes a and b.
func ellipsePerimeter(a, b float64) float64 {
	const n = 200000
	sum := 0.0
	for i := range n {
		th := (float64(i) + 0.5) * 2 * math.Pi / n
		sum += math.Hypot(a*math.Sin(th), b*math.Cos(th))
	}
	return sum * 2 * math.Pi / n
}

// TestCutSectionCylinder catches an area or perimeter that ignores the tilt of
// the cut: the radius 6 cylinder turned about a skew axis is cut by a plane
// through the middle of its length (15 mm from each cap). A plane whose normal makes the angle theta
// with the cylinder's axis cuts an ellipse of semi-axes r and r / cos(theta), so
// the readings are the ellipse's area and perimeter, less the inscribed
// polygon's loss, and every outline point is within the chord of r from the axis.
func TestCutSectionCylinder(t *testing.T) {
	m, _ := decoded(t, "cylinder-rotated")
	const r, length = 6.0, 30.0
	axis := fixture.CylinderRotation(t).Apply(r3.Vec{X: 0, Y: 0, Z: 1})
	// The solid is centrally symmetric, so the middle of its bounds is the middle
	// of its axis, wherever the turn was about.
	box := m.Bounds()
	centre := box.Min.Add(box.Max).Scale(0.5)
	cuts := 0
	for a := range 3 {
		d := [3]float64{axis.X, axis.Y, axis.Z}[a]
		cs := math.Abs(d)
		offset := [3]float64{centre.X, centre.Y, centre.Z}[a]
		sec, err := measure.CutSection(t.Context(), m, a, offset)
		require.NoError(t, err)
		require.Equal(t, [3]int{1, 1, 0}, [3]int{sec.Loops, sec.Regions, sec.Holes}, "axis %d", a)
		area, perimeter := shoelace(sec.Segments, (a+1)%3, (a+2)%3)
		require.InDelta(t, sec.Area.Value, area, vtest.Bound(1e4, 64), "axis %d", a)
		require.InDelta(t, sec.Perimeter.Value, perimeter, vtest.Bound(1e4, 64), "axis %d", a)
		// A plane that tilts more than atan(half length / r) cuts through a cap
		// and reads no ellipse; only the z plane (cos 0.935) cuts the whole side.
		if cs*(length/2) <= r*math.Sqrt(1-cs*cs) {
			continue
		}
		cuts++

		deficit := 4 * fineChord / r
		wantArea := math.Pi * r * r / cs
		require.LessOrEqual(t, sec.Area.Value, wantArea, "axis %d", a)
		require.GreaterOrEqual(t, sec.Area.Value, wantArea*(1-deficit), "axis %d", a)
		wantPerimeter := ellipsePerimeter(r/cs, r)
		require.LessOrEqual(t, sec.Perimeter.Value, wantPerimeter*(1+1e-9), "axis %d", a)
		require.GreaterOrEqual(t, sec.Perimeter.Value, wantPerimeter*(1-deficit), "axis %d", a)

		unit := axis // already unit length
		for _, s := range sec.Segments {
			for _, p := range s {
				rel := p.Sub(centre)
				radial := rel.Sub(unit.Scale(rel.Dot(unit))).Len()
				require.LessOrEqual(t, radial, r+1e-9, "axis %d point %v", a, p)
				require.GreaterOrEqual(t, radial, r-fineChord, "axis %d point %v", a, p)
			}
		}
	}
	require.Equal(t, 1, cuts, "exactly the z plane cuts the whole side")
}

// TestCutSectionCavity catches a cavity that is not subtracted: the 20 mm cube
// with a 5 mm wall is hollow inside (10 mm cavity), so a cut through the middle
// reads 20*20 - 10*10 = 300 and perimeter 80 + 40, as one region with one hole.
func TestCutSectionCavity(t *testing.T) {
	m, _ := decoded(t, "cavity")
	sec, err := measure.CutSection(t.Context(), m, 2, 10)
	require.NoError(t, err)
	require.Equal(t, 300.0, sec.Area.Value)
	require.Equal(t, 120.0, sec.Perimeter.Value)
	require.Equal(t, [3]int{2, 1, 1}, [3]int{sec.Loops, sec.Regions, sec.Holes})
}

// TestCutSectionRefusals catches a sheet or a bad plane being read as a solid.
func TestCutSectionRefusals(t *testing.T) {
	sheet, _ := decoded(t, "sheet-open")
	_, err := measure.CutSection(t.Context(), sheet, 2, 2)
	require.ErrorIs(t, err, decad.ErrNotSolid)

	box, _ := decoded(t, "box")
	_, err = measure.CutSection(t.Context(), box, 3, 0)
	require.Error(t, err)
	_, err = measure.CutSection(t.Context(), box, 0, math.NaN())
	require.Error(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = measure.CutSection(ctx, box, 2, 2)
	require.Error(t, err)
}
