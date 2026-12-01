package session_test

import (
	"context"
	"math"
	"strconv"
	"testing"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/decad-viewer/internal/session"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// rowByName returns the named row of a reading.
func rowByName(t testing.TB, r session.SectionReading, name string) session.Row {
	t.Helper()
	for _, row := range r.Rows {
		if row.Name == name {
			return row
		}
	}
	require.Failf(t, "no row", "reading has no row %q", name)
	return session.Row{Name: "", Value: 0, Unit: "", Bound: 0, Source: "", Note: ""}
}

const (
	nameBox   = "box"
	namePlate = "plate"
)

// outlineCalls returns the section outline calls of a frame: the thick-line
// overlays that belong to no item.
func outlineCalls(l drawlist.DrawList) []drawlist.Call {
	var out []drawlist.Call
	for _, c := range l.Passes[len(l.Passes)-1].Calls {
		if c.State.Program == drawlist.ProgramThickLine && c.Item < 0 && c.Uniforms.Width == drawlist.SectionOutlineWidthPx {
			out = append(out, c)
		}
	}
	return out
}

// TestSectionReadingsBox catches readings of the wrong plane or body: the
// 20 x 10 x 5 box cut by z = 2.5 reads 200 mm² and 60 mm, exact, and by the
// second plane x = 4 reads 50 mm² and 30 mm, one reading per plane in State.
func TestSectionReadingsBox(t *testing.T) {
	s := boxTopDown(t)
	require.Empty(t, s.State().SectionReadings, "no readings while the section is off")

	for _, c := range [][2]string{{cmdSectionAxis, "z"}, {cmdSection, "on"}} {
		_, err := s.Command(c[0], c[1])
		require.NoError(t, err)
	}
	rs := s.State().SectionReadings
	require.Len(t, rs, 1)
	require.Equal(t, "ready", rs[0].Status)
	require.Equal(t, nameBox, rs[0].Name)
	area, perimeter := rowByName(t, rs[0], "section area"), rowByName(t, rs[0], "section perimeter")
	require.Equal(t, session.Row{
		Name: "section area", Value: 200, Unit: "mm²", Bound: 0, Source: "decad", Note: area.Note,
	}, area)
	require.Equal(t, 60.0, perimeter.Value)
	require.Equal(t, "mm", perimeter.Unit)
	require.Equal(t, [3]int{1, 1, 0}, [3]int{rs[0].Loops, rs[0].Regions, rs[0].Holes})

	_, err := s.Command("section-add", "x")
	require.NoError(t, err)
	_, err = s.Command(cmdSectionOffset, "4")
	require.NoError(t, err)
	rs = s.State().SectionReadings
	require.Len(t, rs, 2)
	require.Equal(t, 0, rs[0].Plane)
	require.Equal(t, 1, rs[1].Plane)
	require.Equal(t, 200.0, rowByName(t, rs[0], "section area").Value)
	require.Equal(t, 50.0, rowByName(t, rs[1], "section area").Value)
	require.Equal(t, 30.0, rowByName(t, rs[1], "section perimeter").Value)
	require.Equal(t, "2: x = 4 mm", rs[1].Label)

	// Flipping keeps the other side, and the cut is the same.
	_, err = s.Command("section-flip", "")
	require.NoError(t, err)
	require.Equal(t, 50.0, rowByName(t, s.State().SectionReadings[1], "section area").Value)
}

// TestSectionReadingsFollowOffset catches a cache that serves the reading of
// another offset: a plane swept over the box in x gives the same area at each
// offset (10 x 5 = 50) but a plane in z over the plate with a hole does not, and
// returning to an earlier offset returns the earlier reading.
func TestSectionReadingsFollowOffset(t *testing.T) {
	s := session.New()
	s.SetViewport(scene.Viewport{Width: 256, Height: 128})
	require.NoError(t, s.Load(t.Context(), decodeFixture(t, "plate-hole"), []string{namePlate}))
	_, err := s.Command(cmdSectionAxis, "x")
	require.NoError(t, err)
	_, err = s.Command(cmdSection, "on")
	require.NoError(t, err)
	areaAt := func(x float64) float64 {
		t.Helper()
		_, err := s.Command(cmdSectionOffset, formatFloat(x))
		require.NoError(t, err)
		return rowByName(t, s.State().SectionReadings[0], "section area").Value
	}
	// Plate 40 x 30 x 4 with a hole of radius 5 at x = 20: away from the hole
	// the cut is a 30 x 4 rectangle, through its centre the hole's chord is
	// removed, so it reads 4 * (30 - 10) = 80 at most, less at the chord midpoint.
	far, mid := areaAt(5), areaAt(20)
	require.Equal(t, 120.0, far)
	require.Less(t, mid, 4*(30-10)+1e-9)
	require.Greater(t, mid, 4*(30-10)-2.0)
	for range 150 { // more offsets than the cache holds
		areaAt(5 + 30*float64(len(s.State().SectionReadings))/7.3 + 0.01)
	}
	for i := range 150 {
		areaAt(1 + float64(i)*0.2)
	}
	require.Equal(t, far, areaAt(5))
	require.Equal(t, mid, areaAt(20))
}

func formatFloat(v float64) string { return trimFloat(v) }

// TestSectionReadingsRespectModes catches readings that outlive their
// conditions: a hidden body, a sheet and the exploded view have none, and a
// plane that misses the body reads zero and exact, not an error.
func TestSectionReadingsRespectModes(t *testing.T) {
	s := session.New()
	s.SetViewport(scene.Viewport{Width: 256, Height: 128})
	bodies := append(decodeFixture(t, nameBox), decodeFixture(t, "sheet-open")...)
	bodies = append(bodies, decodeFixture(t, "cavity")...)
	require.NoError(t, s.Load(t.Context(), bodies, []string{nameBox, "sheet", "cavity"}))
	_, err := s.Command(cmdSectionAxis, "z")
	require.NoError(t, err)
	_, err = s.Command(cmdSection, "on")
	require.NoError(t, err)

	rs := s.State().SectionReadings
	require.Len(t, rs, 2, "the sheet is not read")
	require.Equal(t, []string{nameBox, "cavity"}, []string{rs[0].Name, rs[1].Name})
	require.Equal(t, []int{0, 2}, []int{rs[0].Body, rs[1].Body})

	_, err = s.Command("body-visible", "0 0")
	require.NoError(t, err)
	rs = s.State().SectionReadings
	require.Len(t, rs, 1)
	require.Equal(t, "cavity", rs[0].Name)

	_, err = s.Command("section-offset", "-1000")
	require.NoError(t, err)
	_, err = s.Command("section-offset", "10") // inside the cavity body's range
	require.NoError(t, err)
	require.Equal(t, 300.0, rowByName(t, s.State().SectionReadings[0], "section area").Value)
	require.Equal(t, [3]int{2, 1, 1}, [3]int{rs[0].Loops, rs[0].Regions, rs[0].Holes}, "cavity cut is a region with a hole")

	_, err = s.Command("explode", "0.5")
	require.NoError(t, err)
	require.Empty(t, s.State().SectionReadings, "exploded view turns the section off")
	require.Empty(t, outlineCalls(s.Frame()))
	_, err = s.Command("explode", "0")
	require.NoError(t, err)
	require.Len(t, s.State().SectionReadings, 1, "leaving the mode brings the readings back")
}

// TestSectionOutlineDrawn catches an outline that is missing, drawn for the
// wrong cut or clipped by the plane it lies in: the box at z = 2.5 draws four
// segments (a rectangle) in the outline colour, and a second plane clips it
// while the plane's own clip is off.
func TestSectionOutlineDrawn(t *testing.T) {
	s := boxTopDown(t)
	require.Empty(t, outlineCalls(s.Frame()))
	for _, c := range [][2]string{{cmdSectionAxis, "z"}, {cmdSection, "on"}} {
		_, err := s.Command(c[0], c[1])
		require.NoError(t, err)
	}
	calls := outlineCalls(s.Frame())
	require.Len(t, calls, 1)
	c := calls[0]
	require.GreaterOrEqual(t, c.Count, 6*4, "at least four segments of six vertices")
	require.Equal(t, drawlist.SectionOutlineColor, c.Uniforms.Color)
	require.Zero(t, c.Uniforms.Clip, "its own plane does not clip it")

	_, err := s.Command("section-add", "x")
	require.NoError(t, err)
	_, err = s.Command(cmdSectionOffset, "4")
	require.NoError(t, err)
	calls = outlineCalls(s.Frame())
	require.Len(t, calls, 2)
	// Plane 1 (z) is clipped by plane 2 only (x <= 4: normal -x) and plane 2 by
	// plane 1 only (z <= 2.5: normal -z). The fourth entry depends on the
	// overlay's origin, so only the normals are compared.
	normal := func(c drawlist.Call) [3]float32 {
		return [3]float32{c.Uniforms.Clip[0] + 0, c.Uniforms.Clip[1] + 0, c.Uniforms.Clip[2] + 0}
	}
	require.Equal(t, [3]float32{-1, 0, 0}, normal(calls[0]))
	require.Zero(t, calls[0].Uniforms.ClipMore)
	require.Equal(t, [3]float32{0, 0, -1}, normal(calls[1]))
	require.Zero(t, calls[1].Uniforms.ClipMore)
}

// sphereBody returns a UV sphere of radius 10 with about 2*lat*lon triangles.
func sphereBody(t testing.TB, lat, lon int) load.Body {
	t.Helper()
	vs := []r3.Vec{{X: 0, Y: 0, Z: 10}, {X: 0, Y: 0, Z: -10}}
	for i := 1; i < lat; i++ {
		th := math.Pi * float64(i) / float64(lat)
		for j := range lon {
			ph := 2 * math.Pi * float64(j) / float64(lon)
			vs = append(vs, r3.Vec{X: 10 * math.Sin(th) * math.Cos(ph), Y: 10 * math.Sin(th) * math.Sin(ph), Z: 10 * math.Cos(th)})
		}
	}
	id := func(i, j int) int { return 2 + (i-1)*lon + j%lon }
	var tr [][3]int
	for j := range lon {
		tr = append(tr, [3]int{0, id(1, j), id(1, j+1)}, [3]int{1, id(lat-1, j+1), id(lat-1, j)})
	}
	for i := 1; i < lat-1; i++ {
		for j := range lon {
			a, b, c, d := id(i, j), id(i, j+1), id(i+1, j), id(i+1, j+1)
			tr = append(tr, [3]int{a, c, b}, [3]int{b, c, d})
		}
	}
	m, err := decad.NewMeshBody(t.Context(), vs, tr)
	require.NoError(t, err)
	return load.Body{Mesh: m, Sheet: false, Magic: "TEST", ChordMM: 0, SenderBound: load.SenderBound{Present: false, MM: 0}, Name: "", Color: nil, Identity: nil}
}

// TestSectionSettleLargeBody catches a big body that is cut inside State, which
// would stall a dragged slider, and a settle that ignores its context: a sphere
// over session.SyncTriangles reads "pending" until SettleSection runs, then
// reads the area of its mesh's cut (below the circle's, above 99 %), and a
// cancelled settle reads nothing and leaves it pending.
func TestSectionSettleLargeBody(t *testing.T) {
	s := session.New()
	s.SetViewport(scene.Viewport{Width: 256, Height: 128})
	require.NoError(t, s.Load(t.Context(), []load.Body{sphereBody(t, 150, 300)}, []string{"ball"}))
	_, err := s.Command(cmdSectionAxis, "z")
	require.NoError(t, err)
	_, err = s.Command(cmdSection, "on")
	require.NoError(t, err)
	_, err = s.Command(cmdSectionOffset, "0.5")
	require.NoError(t, err)

	rs := s.State().SectionReadings
	require.Equal(t, "pending", rs[0].Status)
	require.Empty(t, rs[0].Rows)
	require.True(t, s.SectionPending())
	require.Empty(t, outlineCalls(s.Frame()), "no outline until the cut is read")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = s.SettleSection(ctx)
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, "pending", s.State().SectionReadings[0].Status)

	read, err := s.SettleSection(t.Context())
	require.NoError(t, err)
	require.True(t, read)
	require.False(t, s.SectionPending())
	rs = s.State().SectionReadings
	require.Equal(t, "ready", rs[0].Status)
	want := math.Pi * (100 - 0.25)
	got := rowByName(t, rs[0], "section area").Value
	require.Less(t, got, want)
	require.Greater(t, got, 0.99*want)
	require.Len(t, outlineCalls(s.Frame()), 1)

	read, err = s.SettleSection(t.Context())
	require.NoError(t, err)
	require.False(t, read, "nothing left to read")
}

func trimFloat(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
