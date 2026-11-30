package e2e_test

import (
	"math"
	"testing"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

// Highlight colours of the viewer (agent-docs/design.md): selection tints at
// alpha 0.5, hover at alpha 0.25, and a selected edge is opaque.
var (
	selectRGB = [3]float64{1, 0.75, 0.25}
	hoverRGB  = [3]float64{0.5, 1, 1}
)

// blend returns base blended with tint at alpha, in 8-bit.
func blend(base [3]byte, tint [3]float64, alpha float64) [3]byte {
	var out [3]byte
	for i := range out {
		out[i] = byte(math.Round(float64(base[i])*(1-alpha) + 255*tint[i]*alpha))
	}
	return out
}

// pickInfo is the lastPick hook's result.
type pickInfo struct {
	Body     int        `json:"body"`
	Triangle int        `json:"triangle"`
	Kind     string     `json:"kind"`
	Index    int        `json:"index"`
	Point    [3]float64 `json:"point"`
}

// lastPick reads the last click's pick, or nil.
func (v *viewer) lastPick(t *testing.T) *pickInfo {
	t.Helper()
	var p *pickInfo
	require.NoError(t, chromedp.Run(v.ctx, chromedp.Evaluate(`decadViewerTest.lastPick()`, &p)))
	return p
}

// click sends a primary-button click at a CSS point.
func (v *viewer) click(t *testing.T, x, y float64) {
	t.Helper()
	v.mouse(t, input.MousePressed, x, y, leftButton)
	v.mouse(t, input.MouseReleased, x, y, leftButton)
}

// selectionCount returns the number of selected items in the page state.
func (v *viewer) selectionCount(t *testing.T) int {
	t.Helper()
	var n int
	require.NoError(t, chromedp.Run(v.ctx, chromedp.Evaluate(`JSON.parse(decadViewer.state()).selection.length`, &n)))
	return n
}

// isoBox returns the front-right view of the box and the pixel, in CSS px of a
// 256 px frame, of a world point, by the analytic orthographic formula of
// TestViewerFaceShading.
func isoBox() (view, func(p [3]float64) (float64, float64)) {
	a := 1 / math.Sqrt2
	vw := ortho([3]float64{boxCentre[0] + 50, boxCentre[1] - 50, boxCentre[2]}, boxCentre)
	return vw, func(p [3]float64) (float64, float64) {
		d := [3]float64{p[0] - boxCentre[0], p[1] - boxCentre[1], p[2] - boxCentre[2]}
		return frameSize/2 + (d[0]*a+d[1]*a)*pxPerMM, frameSize/2 - d[2]*pxPerMM
	}
}

// TestViewerClickSelectsFace catches clicks lost between the DOM and the
// picker, CSS against framebuffer pixel mistakes, and highlights that are not
// drawn: at device scales 1 and 2 a click on the front face centre picks a
// hit point on the plane y = 0 within a pixel of (10, 0, 2.5), selects a face,
// and tints the front face by the selection colour while the right face keeps
// its shading.
func TestViewerClickSelectsFace(t *testing.T) {
	for _, scale := range []float64{1, 2} {
		v := openViewer(t)
		_, _ = v.load(t, corpus(t, "box"))
		require.NoError(t, chromedp.Run(v.ctx, chromedp.EmulateViewport(frameSize, frameSize, chromedp.EmulateScale(scale))))
		vw, px := isoBox()
		v.draw(t, vw)
		a := 1 / math.Sqrt2
		frontX, frontY := px([3]float64{10, 0, 2.5})
		rightX, rightY := px([3]float64{20, 5, 2.5})

		v.click(t, frontX, frontY)
		pick := v.lastPick(t)
		require.NotNil(t, pick, "scale %v", scale)
		require.Equal(t, 0, pick.Body)
		require.Equal(t, "face", pick.Kind)
		require.InDelta(t, 0, pick.Point[1], 1e-6, "scale %v", scale)
		require.InDelta(t, 10, pick.Point[0], 1.0/pxPerMM)
		require.InDelta(t, 2.5, pick.Point[2], 1.0/pxPerMM)
		require.Equal(t, 1, v.selectionCount(t))

		var failed string
		require.NoError(t, chromedp.Run(v.ctx, chromedp.Evaluate(`decadViewerTest.render()`, &failed)))
		require.Empty(t, failed)
		f := v.pixels(t)
		frontBase := lambert(solid, [3]float64{-a, 0, a})
		rightBase := lambert(solid, [3]float64{a, 0, a})
		fx, fy := int(math.Round(frontX*scale)), int(math.Round(frontY*scale))
		rx, ry := int(math.Round(rightX*scale)), int(math.Round(rightY*scale))
		near(t, blend(frontBase, selectRGB, 0.5), f.at(fx, fy), "selected front face at scale %v", scale)
		near(t, rightBase, f.at(rx, ry), "unselected right face at scale %v", scale)
		v.requireNoPanics(t)
	}
}

// TestViewerClickEmptyClears catches a click on nothing that keeps the
// selection or the pick, and the Escape shortcut: the selection empties and
// lastPick is null.
func TestViewerClickEmptyClears(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "box"))
	vw, px := isoBox()
	v.draw(t, vw)
	x, y := px([3]float64{10, 0, 2.5})
	v.click(t, x, y)
	require.Equal(t, 1, v.selectionCount(t))

	v.click(t, 8, 8)
	require.Zero(t, v.selectionCount(t))
	require.Nil(t, v.lastPick(t))

	v.click(t, x, y)
	require.Equal(t, 1, v.selectionCount(t))
	v.pressKey(t, "\x1b") // Escape
	require.Zero(t, v.selectionCount(t))
	v.requireNoPanics(t)
}

// TestViewerHoverTint catches a hover that is not drawn or never cleared: with
// the cursor over the front face its pixel carries the hover tint, and after
// the cursor leaves the canvas it is the plain shading again.
func TestViewerHoverTint(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "box"))
	vw, px := isoBox()
	plain := v.draw(t, vw)
	x, y := px([3]float64{10, 0, 2.5})
	a := 1 / math.Sqrt2
	base := lambert(solid, [3]float64{-a, 0, a})

	v.mouse(t, input.MouseMoved, x, y, nil)
	var failed string
	require.NoError(t, chromedp.Run(v.ctx, chromedp.Evaluate(`decadViewerTest.render()`, &failed)))
	near(t, blend(base, hoverRGB, 0.25), v.pixels(t).at(int(x), int(y)), "hovered front face")
	require.Zero(t, v.selectionCount(t))

	v.mouse(t, input.MouseMoved, 400, 400, nil)
	require.NoError(t, chromedp.Run(v.ctx, chromedp.Evaluate(`decadViewerTest.render()`, &failed)))
	require.Equal(t, plain.RGBA, v.pixels(t).RGBA)
	v.requireNoPanics(t)
}

// TestViewerEdgeHighlight catches edge picks that never reach the screen: in
// the front view a click one pixel inside the bottom front edge selects an
// edge, and the thick highlight line draws the selection colour on the
// background one pixel below the edge, where there was only the clear colour.
func TestViewerEdgeHighlight(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "box"))
	plain := v.draw(t, frontView(boxCentre))
	row := frameSize/2 + int(2.5*pxPerMM) // z = 0
	require.Equal(t, clearRGB, plain.at(frameSize/2, row+1))

	v.click(t, frameSize/2, float64(row)-1)
	pick := v.lastPick(t)
	require.NotNil(t, pick)
	require.Equal(t, "edge", pick.Kind)

	var failed string
	require.NoError(t, chromedp.Run(v.ctx, chromedp.Evaluate(`decadViewerTest.render()`, &failed)))
	near(t, [3]byte{255, 191, 64}, v.pixels(t).at(frameSize/2, row+1), "edge highlight below the edge")
	v.requireNoPanics(t)
}
