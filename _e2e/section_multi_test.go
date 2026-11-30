package e2e_test

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

// obliqueView is an orthographic view of target from the direction eyeDir (a
// vector from the target toward the eye), 8 px per mm, with +Z up the screen.
func obliqueView(target, eyeDir [3]float64) view {
	n := norm3(eyeDir)
	return view{
		Projection: "ortho",
		Eye:        [3]float64{target[0] + 60*n[0], target[1] + 60*n[1], target[2] + 60*n[2]},
		Target:     target, Up: [3]float64{0, 0, 1},
		HalfHeightMM: frameSize / 2 / pxPerMM, FovYDeg: 45,
	}
}

func norm3(v [3]float64) [3]float64 {
	l := math.Sqrt(v[0]*v[0] + v[1]*v[1] + v[2]*v[2])
	return [3]float64{v[0] / l, v[1] / l, v[2] / l}
}

func dot3(a, b [3]float64) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }

func cross3(a, b [3]float64) [3]float64 {
	return [3]float64{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

// basis returns the screen right, screen up and toward-the-eye unit vectors of an
// orthographic view with Up = +Z, worked from the view's eye and target alone.
func basis(v view) (right, up, back [3]float64) {
	back = norm3([3]float64{v.Eye[0] - v.Target[0], v.Eye[1] - v.Target[1], v.Eye[2] - v.Target[2]})
	right = norm3(cross3([3]float64{0, 0, 1}, back))
	up = cross3(back, right)
	return right, up, back
}

// worldPixel returns the column and row of world point p in the view, by the
// orthographic projection worked by hand: 8 px per mm about the frame centre.
func worldPixel(v view, p [3]float64) (col, row int) {
	right, up, _ := basis(v)
	d := [3]float64{p[0] - v.Target[0], p[1] - v.Target[1], p[2] - v.Target[2]}
	return int(math.Round(frameSize/2 + dot3(d, right)*pxPerMM)), int(math.Round(frameSize/2 - dot3(d, up)*pxPerMM))
}

// faceRGB is the Lambert colour of a face with world normal n seen in the view:
// the light is fixed in view space, so n is first taken to view space.
func faceRGB(v view, n [3]float64) [3]byte {
	right, up, back := basis(v)
	return lambert(solid, [3]float64{dot3(n, right), dot3(n, up), dot3(n, back)})
}

// probe is a world point on a surface and the colour the pixel must have.
type probe struct {
	name  string
	point [3]float64
	want  [3]byte
}

func requireProbes(t *testing.T, vw view, f frame, probes []probe) {
	t.Helper()
	for _, p := range probes {
		col, row := worldPixel(vw, p.point)
		near(t, p.want, f.at(col, row), "%s at %v (pixel %d, %d)", p.name, p.point, col, row)
	}
}

// sectionPlanes sets up the planes: each entry is axis, offset and whether it is
// flipped (keeps the part at or above the offset).
type planeSpec struct {
	axis   string
	offset string
	flip   bool
}

func (v *viewer) setPlanes(t *testing.T, planes ...planeSpec) {
	t.Helper()
	for i, p := range planes {
		if i == 0 {
			require.Empty(t, v.run(t, "section-axis", p.axis))
		} else {
			require.Empty(t, v.run(t, "section-add", p.axis))
		}
		require.Empty(t, v.run(t, "section-offset", p.offset))
		if p.flip {
			require.Empty(t, v.run(t, "section-flip", ""))
		}
	}
	require.Empty(t, v.run(t, "section", "on"))
}

// TestViewerSectionCornerCut catches a cap that ignores the other plane. The box
// is cut by z <= 2.5 and x <= 10 and seen from above, in front and to the right.
// The z cap, the x cap and the front face show where they are. A pixel on the
// z plane beyond x = 10, where a cap not clipped by the x plane would paint, is
// the clear colour.
func TestViewerSectionCornerCut(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "box"))
	vw := obliqueView([3]float64{5, 5, 1.25}, [3]float64{0.25, -0.5, 1})
	v.setPlanes(t, planeSpec{"z", "2.5", false}, planeSpec{"x", "10", false})
	f := v.draw(t, vw)
	requireProbes(t, vw, f, []probe{
		{"z cap", [3]float64{5, 5, 2.5}, capRGB},
		{"z cap near the x plane", [3]float64{9, 8, 2.5}, capRGB},
		{"x cap", [3]float64{10, 5, 1.25}, capRGB},
		{"front face", [3]float64{5, 0, 1.25}, faceRGB(vw, [3]float64{0, -1, 0})},
		{"z plane beyond the x cut", [3]float64{15, 5, 2.5}, clearRGB},
	})
	v.requireNoPanics(t)
}

// TestViewerSectionStaleCount catches a stencil count that one plane leaves for
// the next. The planes z <= 2.5 then x <= 10 are seen from +X, above. The ray
// through (15, 5, 2.5) meets the z plane inside the box, at a point the x plane
// cuts away, so that cap is not drawn and its count is left in the stencil
// buffer. The same ray meets the x plane at (10, 5, -2), under the box, where
// no cap belongs: the pixel is the clear colour, not the cap colour a leftover
// count would draw.
func TestViewerSectionStaleCount(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "box"))
	v.setPlanes(t, planeSpec{"z", "2.5", false}, planeSpec{"x", "10", false})
	vw := obliqueView([3]float64{10, 5, 1.25}, [3]float64{1, 0, 0.9})
	f := v.draw(t, vw)
	requireProbes(t, vw, f, []probe{
		{"ray through the cut z cap and the empty x plane", [3]float64{15, 5, 2.5}, clearRGB},
		{"x cap", [3]float64{10, 5, 1.25}, capRGB},
		{"z cap", [3]float64{5, 5, 2.5}, capRGB},
	})
	v.requireNoPanics(t)
}

// TestViewerSectionSlab catches a cap that disappears where the ray leaves the
// kept region inside the solid. The planes x >= 5 and x <= 15 keep a slab; seen
// from -X with the eye slightly above, the ray through a point on the x = 5 plane
// passes through the solid, leaves the slab at x = 15 still inside it, and a
// stencil count over the whole kept ray is zero there. The x = 5 cap, and from
// +X the x = 15 cap, must still show. The cut top at x < 5 is clipped.
func TestViewerSectionSlab(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "box"))
	v.setPlanes(t, planeSpec{"x", "5", true}, planeSpec{"x", "15", false})

	left := obliqueView([3]float64{10, 5, 2.5}, [3]float64{-1, -0.25, 0.15})
	f := v.draw(t, left)
	requireProbes(t, left, f, []probe{
		{"x = 5 cap, low", [3]float64{5, 4, 1}, capRGB},
		{"x = 5 cap, high", [3]float64{5, 4, 4}, capRGB},
		{"x = 5 cap, centre", [3]float64{5, 5, 2.5}, capRGB},
		{"top inside the slab", [3]float64{9, 5, 5}, faceRGB(left, [3]float64{0, 0, 1})},
	})

	right := obliqueView([3]float64{10, 5, 2.5}, [3]float64{1, -0.25, 0.15})
	f = v.draw(t, right)
	requireProbes(t, right, f, []probe{
		{"x = 15 cap, high", [3]float64{15, 4, 4}, capRGB},
		{"x = 15 cap, centre", [3]float64{15, 5, 2.5}, capRGB},
		{"top inside the slab", [3]float64{11, 5, 5}, faceRGB(right, [3]float64{0, 0, 1})},
	})
	v.requireNoPanics(t)
}

// TestViewerSectionThreePlanes catches caps of three planes meeting at a corner:
// x <= 10, y <= 5 and z <= 2.5 seen from above, behind and to the right, each of
// the three cut faces is the flat cap colour and the box's far side is gone.
func TestViewerSectionThreePlanes(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "box"))
	v.setPlanes(t, planeSpec{"z", "2.5", false}, planeSpec{"x", "10", false}, planeSpec{"y", "5", false})
	vw := obliqueView([3]float64{5, 2.5, 1.25}, [3]float64{0.25, 0.5, 1})
	f := v.draw(t, vw)
	requireProbes(t, vw, f, []probe{
		{"z cap", [3]float64{5, 2.5, 2.5}, capRGB},
		{"x cap", [3]float64{10, 2.5, 1.25}, capRGB},
		{"y cap", [3]float64{5, 5, 1.25}, capRGB},
		{"back face", [3]float64{5, 10, 1.25}, clearRGB},
	})
	v.requireNoPanics(t)
}

// TestViewerSectionCavityCombined catches caps that fill a cavity or leak past
// the other plane. The cavity cube is 20 mm with a void from 5 to 15 mm. Cut at
// z <= 10 and x <= 10 and seen from above, the wall at x = 2.5 is cap, the void
// shows its floor shaded like an upward face, and beyond x = 10 is the clear colour.
func TestViewerSectionCavityCombined(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "cavity"))
	v.setPlanes(t, planeSpec{"z", "10", false}, planeSpec{"x", "10", false})
	vw := topDown(10, 10)
	f := v.draw(t, vw)
	col := func(x float64) int { return frameSize/2 + int(math.Round((x-10)*pxPerMM)) }
	row := frameSize / 2
	near(t, capRGB, f.at(col(2.5), row), "wall")
	near(t, capRGB, f.at(col(2.5), row-40), "wall, off axis")
	near(t, lambert(solid, [3]float64{0, 0, 1}), f.at(col(7.5), row), "void floor")
	require.Equal(t, clearRGB, f.at(col(12.5), row), "cut void beyond x = 10")
	require.Equal(t, clearRGB, f.at(col(17.5), row), "cut wall beyond x = 10")
	v.requireNoPanics(t)
}

// planesState is the section planes part of the page state.
type planesState struct {
	Planes struct {
		Current int `json:"current"`
		Planes  []struct {
			Axis    string  `json:"axis"`
			Offset  float64 `json:"offset"`
			Animate bool    `json:"animate"`
		} `json:"planes"`
	} `json:"sectionPlanes"`
}

func (a *appPage) planes(t *testing.T) planesState {
	t.Helper()
	var text string
	a.eval(t, `decadViewer.state()`, &text)
	var st planesState
	require.NoError(t, json.Unmarshal([]byte(text), &st))
	return st
}

// TestAppSectionPlanes catches plane controls that do nothing: Add plane adds a
// plane on the chosen axis and lists it, the menu selects the plane the other
// controls change, Animate sweeps the offset by itself in real time, and Remove
// drops the plane.
func TestAppSectionPlanes(t *testing.T) {
	a := openApp(t, "box")
	require.NoError(t, chromedp.Run(a.ctx, chromedp.SetValue("#section-axis", "z", chromedp.ByID)))
	a.eval(t, `document.getElementById("section-axis").dispatchEvent(new Event("change", {bubbles: true}))`, nil)
	a.click(t, "#section-on")
	a.click(t, "#plane-add")
	st := a.planes(t)
	require.Equal(t, 1, st.Planes.Current)
	require.Len(t, st.Planes.Planes, 2)
	require.Equal(t, "z", st.Planes.Planes[1].Axis)

	require.NoError(t, chromedp.Run(a.ctx, chromedp.SetValue("#plane-select", "0", chromedp.ByID)))
	a.eval(t, `document.getElementById("plane-select").dispatchEvent(new Event("change", {bubbles: true}))`, nil)
	require.Equal(t, 0, a.planes(t).Planes.Current)

	// Read the still plane before the sweep starts: the animated plane moves in
	// real time, so its offset after the click is not the other plane's.
	standing := a.planes(t).Planes.Planes[1].Offset
	a.click(t, "#section-animate")
	start := a.planes(t).Planes.Planes[0]
	require.True(t, start.Animate)
	require.Eventually(t, func() bool {
		return a.planes(t).Planes.Planes[0].Offset != start.Offset
	}, 5*time.Second, 100*time.Millisecond, "the animated plane never moved")
	require.Equal(t, standing, a.planes(t).Planes.Planes[1].Offset, "the other plane stands still")

	a.click(t, "#section-animate")
	a.click(t, "#plane-remove")
	require.Len(t, a.planes(t).Planes.Planes, 1)
}
