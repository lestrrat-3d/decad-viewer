package e2e_test

import (
	"encoding/json"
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
// in the top view selects the top face, whose area reads 200 mm² from the mesh,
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
	require.Equal(t, "mesh", area.Source)

	require.Empty(t, v.run(t, "pickmode", "body"))
	v.click(t, 128, 128)
	for _, r := range v.readouts(t) {
		rows = r
	}
	vol := rowValue(t, rows, "volume")
	require.InDelta(t, 1000, vol.Value, 1e-9)
	require.Equal(t, "decad", vol.Source)
	require.InDelta(t, 700, rowValue(t, rows, "area").Value, 1e-9)
	v.requireNoPanics(t)
}
