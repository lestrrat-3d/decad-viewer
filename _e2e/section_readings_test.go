package e2e_test

import (
	"math"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

// outlineRGB is the section outline colour (agent-docs/design.md) in 8-bit: the
// cap colour mixed three quarters toward white.
var outlineRGB = [3]byte{
	byte(math.Round((0.875*0.25 + 0.75) * 255)),
	byte(math.Round((0.375*0.25 + 0.75) * 255)),
	byte(math.Round((0.25*0.25 + 0.75) * 255)),
}

// TestViewerSectionOutline catches an outline that is missing, off the cut or
// painted over by the cap: looking down at the box cut at z = 2.5, the footprint
// edge at y = 0 (row 168) shows the outline colour within a pixel of the edge,
// six pixels inside it is the cap colour and six outside it is the clear
// colour.
func TestViewerSectionOutline(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "box"))
	v.draw(t, topDown(5, 2.5))
	require.Empty(t, v.run(t, "section-axis", "z"))
	require.Empty(t, v.run(t, "section", "on"))
	f := v.render(t)
	const col, edgeRow = frameSize / 2, 168
	found := false
	for row := edgeRow - 1; row <= edgeRow+1; row++ {
		found = found || near2(outlineRGB, f.at(col, row))
	}
	require.True(t, found, "no outline pixel near the edge: %v %v %v",
		f.at(col, edgeRow-1), f.at(col, edgeRow), f.at(col, edgeRow+1))
	near(t, capRGB, f.at(col, edgeRow-6), "cap inside the outline")
	require.Equal(t, clearRGB, f.at(col, edgeRow+6), "clear outside the outline")
	v.requireNoPanics(t)
}

// TestAppSectionReadings catches a panel block that shows no reading or the wrong
// plane's: the box cut at z = 2.5 lists 200 mm² and 60 mm for plane 1 and body
// "box.dcs", a second plane at x = 4 adds 50 mm² and 30 mm for plane 2, and the
// exploded view empties the block.
func TestAppSectionReadings(t *testing.T) {
	a := openApp(t, "box")
	require.NoError(t, chromedp.Run(a.ctx, chromedp.SetValue("#section-axis", "z", chromedp.ByID)))
	a.eval(t, `document.getElementById("section-axis").dispatchEvent(new Event("change", {bubbles: true}))`, nil)
	a.click(t, "#section-on")
	text := a.text(t, "#section-readings")
	require.Contains(t, text, "Plane 1 · z = 2.5 mm")
	require.Contains(t, text, "box.dcs")
	require.Contains(t, text, "section area200 mm²")
	require.Contains(t, text, "section perimeter60 mm")
	require.Contains(t, text, "1 region")

	a.eval(t, `decadViewer.run("section-add", "x"); decadViewer.run("section-offset", "4")`, nil)
	text = a.text(t, "#section-readings")
	require.Contains(t, text, "Plane 2 · x = 4 mm")
	require.Contains(t, text, "section area50 mm²")
	require.Contains(t, text, "section perimeter30 mm")

	a.eval(t, `decadViewer.run("explode", "0.5")`, nil)
	require.Empty(t, a.text(t, "#section-readings"))
}
