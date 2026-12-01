package fixture

import (
	"testing"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/r3"
	"github.com/lestrrat-3d/sketch"
	"github.com/lestrrat-3d/units"
	"github.com/stretchr/testify/require"
)

// entry is one catalogue row: the fixture name and the function that builds
// its body with decad.
type entry struct {
	name  string
	build func(t testing.TB) *decad.Body
}

// catalogue lists the fixtures in the order Names reports them. Dimensions
// are integers in mm so axis-aligned planar bounds are exact on every arch.
var catalogue = []entry{
	{"box", buildBox},
	{"plate-hole", buildPlateHole},
	{"cylinder-rotated", buildCylinderRotated},
	{"cavity", buildCavity},
	{"cone", buildCone},
	{"sheet-open", buildSheetOpen},
	{"rounded-box", buildRoundedBox},
}

// The rotated cylinder is turned about an axis that is parallel to no world
// axis, so its own axis ends up off every world axis.
var cylinderRotationAxis = r3.Vec{X: 1, Y: 2, Z: 3}

// cylinderRotationDeg is the angle in degrees `cylinder-rotated` is turned by.
const cylinderRotationDeg = 35.0

// CylinderRotation returns the rotation applied to `cylinder-rotated`, so a
// test can compute the analytic placement from the same inputs.
func CylinderRotation(t testing.TB) r3.Transform {
	t.Helper()
	rot, err := r3.Rotation(cylinderRotationAxis, units.Degrees(cylinderRotationDeg))
	require.NoError(t, err)
	return rot
}

func mm(v float64) units.Value { return units.Millimeters(v) }

// newSketch returns a sketch on the world XY plane.
func newSketch(t testing.TB) *sketch.Sketch {
	t.Helper()
	w := sketch.NewWorld()
	s, err := w.CreateSketch(w.XY())
	require.NoError(t, err)
	return s
}

// solvedProfiles solves s and returns its profiles.
func solvedProfiles(t testing.TB, s *sketch.Sketch) []*sketch.Profile {
	t.Helper()
	_, err := s.Solve(t.Context())
	require.NoError(t, err)
	return s.Profiles()
}

// extrude extrudes the profile by depth mm along the sketch normal.
func extrude(t testing.TB, s *sketch.Sketch, p *sketch.Profile, depth float64) *decad.Body {
	t.Helper()
	body, err := decad.Extrude(decad.New(), s, p,
		decad.Distance{D: mm(depth), Dir: decad.Along}).Do(t.Context())
	require.NoError(t, err)
	return body
}

// buildRect extrudes a w x h rectangle with its corner at the origin by depth.
func buildRect(t testing.TB, w, h, depth float64) *decad.Body {
	t.Helper()
	s := newSketch(t)
	rect := s.CreateRectangle(0, 0, w, h)
	s.Fix(rect.A)
	profiles := solvedProfiles(t, s)
	require.Len(t, profiles, 1)
	return extrude(t, s, profiles[0], depth)
}

func buildBox(t testing.TB) *decad.Body { return buildRect(t, 20, 10, 5) }

// roundedBoxRadius is the radius in mm of the fillets of `rounded-box`.
const roundedBoxRadius = 2

// buildRoundedBox is the 20 x 10 x 5 box with the four edges parallel to X
// rounded: six planes and four quarter cylinders, each tangent to the planes
// beside it.
func buildRoundedBox(t testing.TB) *decad.Body {
	box := buildRect(t, 20, 10, 5)
	body, err := decad.Fillet(box, decad.Edges(decad.ParallelTo(r3.Vec{X: 1, Y: 0, Z: 0})), mm(roundedBoxRadius)).Do(t.Context())
	require.NoError(t, err)
	return body
}

func buildPlateHole(t testing.TB) *decad.Body {
	s := newSketch(t)
	rect := s.CreateRectangle(0, 0, 40, 30)
	s.Fix(rect.A)
	centre := s.CreatePoint(20, 15)
	s.Fix(centre)
	s.CreateCircle(centre, 5)
	profiles := solvedProfiles(t, s)

	// The sketch holds two regions: the plate with a hole, and the disc
	// inside the hole. Extrude only the plate.
	var plate *sketch.Profile
	for _, p := range profiles {
		if len(p.Holes) == 1 {
			plate = p
		}
	}
	require.NotNil(t, plate, "no profile with a hole among %d profiles", len(profiles))
	return extrude(t, s, plate, 4)
}

func buildCylinderRotated(t testing.TB) *decad.Body {
	s := newSketch(t)
	centre := s.CreatePoint(0, 0)
	s.Fix(centre)
	s.CreateCircle(centre, 6)
	profiles := solvedProfiles(t, s)
	require.Len(t, profiles, 1)
	body := extrude(t, s, profiles[0], 30)

	rotated, err := decad.Transform(body, CylinderRotation(t)).Do(t.Context())
	require.NoError(t, err)
	return rotated
}

func buildCavity(t testing.TB) *decad.Body {
	cube := buildRect(t, 20, 20, 20)
	hollow, err := decad.ShellClosed(cube, mm(5)).Do(t.Context())
	require.NoError(t, err)
	return hollow
}

// buildCone revolves a frustum profile about the sketch's V axis: radius 10 at
// the base, 5 at the top, 15 tall.
func buildCone(t testing.TB) *decad.Body {
	s := newSketch(t)
	pts := []*sketch.Point{
		s.CreatePoint(0, 0), s.CreatePoint(10, 0), s.CreatePoint(5, 15), s.CreatePoint(0, 15),
	}
	for i, p := range pts {
		s.Fix(p)
		s.CreateLine(p, pts[(i+1)%len(pts)])
	}
	profiles := solvedProfiles(t, s)
	require.Len(t, profiles, 1)

	body, err := decad.Revolve(decad.New(), s, profiles[0],
		decad.SketchLine{Start: decad.Point2{U: 0, V: 0}, End: decad.Point2{U: 0, V: 15}},
		decad.FullRevolution{}).Do(t.Context())
	require.NoError(t, err)
	return body
}

// buildSheetOpen extrudes an open two-line chain 5 mm along the sketch normal.
// The result is a sheet of two perpendicular planar walls: 20 mm along X, then
// 10 mm along Y.
func buildSheetOpen(t testing.TB) *decad.Body {
	s := newSketch(t)
	a, b, c := s.CreatePoint(0, 0), s.CreatePoint(20, 0), s.CreatePoint(20, 10)
	for _, p := range []*sketch.Point{a, b, c} {
		s.Fix(p)
	}
	s.CreateLine(a, b)
	s.CreateLine(b, c)
	_, err := s.Solve(t.Context())
	require.NoError(t, err)
	chains := s.Chains()
	require.Len(t, chains, 1)

	body, err := decad.Extrude(decad.New(), s, chains[0],
		decad.Distance{D: mm(5), Dir: decad.Along}).Do(t.Context())
	require.NoError(t, err)
	require.Equal(t, decad.BodySheet, body.Kind())
	return body
}
