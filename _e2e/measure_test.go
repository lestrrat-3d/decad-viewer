package e2e_test

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

// readoutRow is one reading of the page state.
type readoutRow struct {
	Name   string  `json:"name"`
	Value  float64 `json:"value"`
	Bound  float64 `json:"bound"`
	Source string  `json:"source"`
}

// readouts returns the readings of the page state by title.
func (v *viewer) readouts(t *testing.T) map[string][]readoutRow {
	t.Helper()
	var text string
	require.NoError(t, chromedp.Run(v.ctx, chromedp.Evaluate(`decadViewer.state()`, &text)))
	var st struct {
		Readouts []struct {
			Title string       `json:"title"`
			Rows  []readoutRow `json:"rows"`
		} `json:"readouts"`
	}
	require.NoError(t, json.Unmarshal([]byte(text), &st))
	out := map[string][]readoutRow{}
	for _, r := range st.Readouts {
		out[r.Title] = r.Rows
	}
	return out
}

func rowValue(t *testing.T, rows []readoutRow, name string) readoutRow {
	t.Helper()
	for _, r := range rows {
		if r.Name == name {
			return r
		}
	}
	require.Failf(t, "no row", "%q in %v", name, rows)
	return readoutRow{Name: "", Value: 0, Bound: 0, Source: ""}
}

// TestViewerDistanceMeasure catches a measurement lost between the clicks and the
// page: in the top view (8 px per mm, the frame centre at (10, 5, 5)) clicks on
// the pixels of the top-face points (8, 2, 5) and (11, 6, 5) read a distance of
// exactly 5 mm with dx 3 and dy 4, within the tessellation bound, and the
// dimension line is drawn in the measure colour over the box at the midpoint.
func TestViewerDistanceMeasure(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "box"))
	v.draw(t, topDown(5, 5))
	require.Empty(t, v.run(t, "measure", "distance"))

	v.click(t, 112, 152) // (8, 2)
	v.click(t, 136, 120) // (11, 6)
	rows := v.readouts(t)["distance"]
	require.NotEmpty(t, rows)
	d := rowValue(t, rows, "distance")
	require.InDelta(t, 5, d.Value, 1e-9)
	require.InDelta(t, 3, rowValue(t, rows, "dx").Value, 1e-9)
	require.InDelta(t, 4, rowValue(t, rows, "dy").Value, 1e-9)
	require.InDelta(t, 0.2, d.Bound, 1e-9)
	require.Equal(t, "points", d.Source)

	f := v.render(t)
	near(t, [3]byte{255, 223, 0}, f.at(124, 136), "dimension line at the midpoint (9.5, 4)")
	near(t, lambert(solid, [3]float64{0, 0, 1}), f.at(150, 110), "box away from the line")
	v.requireNoPanics(t)
}

// TestViewerSelectionReadouts catches readings that do not reach the page: a click
// in the top view selects the top face, whose area reads decad's exact 200 mm²,
// and in body mode the box reads decad's exact 1000 mm³ and 700 mm².
func TestViewerSelectionReadouts(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "box"))
	v.draw(t, topDown(5, 5))

	v.click(t, 128, 128)
	var title string
	var rows []readoutRow
	for k, r := range v.readouts(t) {
		title, rows = k, r
	}
	require.Contains(t, title, "face")
	area := rowValue(t, rows, "area")
	require.InDelta(t, 200, area.Value, 1e-9)
	require.Equal(t, "decad", area.Source)

	require.Empty(t, v.run(t, "pickmode", "body"))
	v.click(t, 128, 128)
	for _, r := range v.readouts(t) {
		rows = r
	}
	vol := rowValue(t, rows, "volume")
	require.InDelta(t, 1000, vol.Value, 1e-9)
	require.Equal(t, "decad", vol.Source)
	require.InDelta(t, 700, rowValue(t, rows, "area").Value, 1e-9)
	// Mass, centre and inertia are decad's reading of the mesh: 1 g at 1 g/cm³,
	// the centre (10, 5, 2.5) and V rho / 12000 (b² + c²) g·mm² about X.
	mass := rowValue(t, rows, "mass")
	require.Equal(t, "decad", mass.Source)
	require.InDelta(t, 1, mass.Value, 1e-9)
	require.InDelta(t, 2.5, rowValue(t, rows, "centre z").Value, 1e-9)
	require.InDelta(t, 1000.0/1000/12*(10*10+5*5), rowValue(t, rows, "inertia xx").Value, 1e-9)
	require.Equal(t, "decad", rowValue(t, rows, "inertia xx").Source)
	v.requireNoPanics(t)
}

// TestViewerFaceAndEdgeIdentity catches a face or edge taken from the crease
// angle instead of decad's: the 20 x 10 x 5 box with 2 mm fillets along X, seen
// from above (8 px per mm, the frame centre at (10, 5)). The pixel of the point
// (8, 0.5), on the fillet beside the near top edge, selects that fillet alone,
// named as a cylinder, with decad's closed-form area 20 pi mm². The pixel of
// (8, 2), on the tangent line where the fillet meets the top plane, selects an
// edge of exactly 20 mm that the crease angle cannot find. The end arc at
// (0, 1) is a quarter circle of length pi.
func TestViewerFaceAndEdgeIdentity(t *testing.T) {
	v := openViewer(t)
	msg, n := v.load(t, corpus(t, "rounded-box"))
	require.Empty(t, msg)
	require.Equal(t, 1, n)
	v.draw(t, topDown(5, 5))

	only := func() (string, []readoutRow) {
		got := v.readouts(t)
		require.Len(t, got, 1)
		for k, r := range got {
			return k, r
		}
		return "", nil
	}

	v.click(t, 112, 164) // (8, 0.5)
	title, rows := only()
	require.Contains(t, title, "(cylinder)")
	area := rowValue(t, rows, "area")
	require.InDelta(t, 20*math.Pi, area.Value, 1e-9)
	require.Equal(t, "decad", area.Source)

	v.click(t, 112, 152) // (8, 2)
	title, rows = only()
	require.Contains(t, title, "edge")
	length := rowValue(t, rows, "length")
	require.Equal(t, 20.0, length.Value)
	require.Equal(t, "decad", length.Source)

	require.Empty(t, v.run(t, "pickmode", "edge"))
	v.click(t, 48, 160) // (0, 1)
	_, rows = only()
	require.InDelta(t, math.Pi, rowValue(t, rows, "length").Value, 1e-9)
	v.requireNoPanics(t)
}

// TestViewerBodyClearance catches a body distance taken from the clicked
// points: in the STEP assembly, with the distance tool on and the top view over
// (10, 15) at 8 px per mm, a click on block-left's top face at (10, 5) and one
// on block-right's at (24, 25) read a point distance of sqrt(14^2 + 20^2) and
// decad's clearance of the two blocks, exactly 10 mm along Y with the closest
// points (20, 10, 4) and (20, 20, 4); the segment between them is drawn in the
// clearance colour.
func TestViewerBodyClearance(t *testing.T) {
	v := openViewer(t)
	msg, n := v.load(t, corpusFile(t, "assembly", "step"))
	require.Empty(t, msg)
	require.Equal(t, 4, n)
	v.draw(t, topDown(15, 9))
	require.Empty(t, v.run(t, "measure", "distance"))

	v.click(t, 128, 208) // (10, 5)
	v.click(t, 240, 48)  // (24, 25)
	var clearance []readoutRow
	for title, rows := range v.readouts(t) {
		if strings.HasPrefix(title, "clearance") {
			require.Equal(t, "clearance: block-left ↔ block-right", title)
			clearance = rows
		}
	}
	require.NotEmpty(t, clearance)
	d := rowValue(t, clearance, "distance")
	require.InDelta(t, 10, d.Value, 1e-9)
	require.Equal(t, "decad", d.Source)
	for name, want := range map[string]float64{"a x": 20, "a y": 10, "a z": 4, "b x": 20, "b y": 20, "b z": 4} {
		require.InDelta(t, want, rowValue(t, clearance, name).Value, 1e-9, name)
	}
	// Block-left is 20 mm wide and block-right sits 10 mm up: the midpoint of the
	// segment, (20, 15, 4), is hidden under the blocks' top faces only if drawn
	// with depth; the segment is drawn on top, so the pixel at (20, 15) is its colour.
	f := v.render(t)
	near(t, [3]byte{64, 230, 230}, f.at(208, 128), "closest-point segment at (20, 15)")
	v.requireNoPanics(t)
}
