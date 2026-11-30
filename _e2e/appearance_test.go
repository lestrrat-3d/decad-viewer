package e2e_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

// run sends a command through the page's bridge and returns its error text.
func (v *viewer) run(t *testing.T, name, arg string) string {
	t.Helper()
	var res struct {
		Error string `json:"error"`
	}
	script := fmt.Sprintf(`(() => { const r = decadViewer.run(%q, %q); return {error: r.error || ""}; })()`, name, arg)
	require.NoError(t, chromedp.Run(v.ctx, chromedp.Evaluate(script, &res)))
	return res.Error
}

// render draws one frame and returns it.
func (v *viewer) render(t *testing.T) frame {
	t.Helper()
	var failed string
	require.NoError(t, chromedp.Run(v.ctx, chromedp.Evaluate(`decadViewerTest.render()`, &failed)))
	require.Empty(t, failed)
	return v.pixels(t)
}

// addBody appends a body file to the shown scene.
func (v *viewer) addBody(t *testing.T, data []byte, name string) {
	t.Helper()
	var res struct {
		Error string `json:"error"`
	}
	script := fmt.Sprintf(`(async () => {
		const bytes = Uint8Array.from(atob(%q), (c) => c.charCodeAt(0));
		try { await decadViewerTest.load(bytes, %q, true); return {error: ""}; } catch (e) { return {error: String(e)}; }
	})()`, base64.StdEncoding.EncodeToString(data), name)
	require.NoError(t, chromedp.Run(v.ctx, chromedp.Evaluate(script, &res, awaitPromise)))
	require.Empty(t, res.Error)
}

// bodyState is one body in the page state.
type bodyState struct {
	Name    string `json:"name"`
	Color   string `json:"color"`
	Visible bool   `json:"visible"`
}

func (v *viewer) bodies(t *testing.T) []bodyState {
	t.Helper()
	var text string
	require.NoError(t, chromedp.Run(v.ctx, chromedp.Evaluate(`decadViewer.state()`, &text)))
	var st struct {
		Bodies []bodyState `json:"bodies"`
	}
	require.NoError(t, json.Unmarshal([]byte(text), &st))
	return st.Bodies
}

// TestViewerDisplayModes catches display modes that are not drawn: at the
// centre of the box's front face, shaded and shaded-edges show the face colour;
// wireframe shows the clear colour there, since it has no surfaces, but a body
// coloured line on the front-bottom edge; hidden-line shows the clear colour
// (the surfaces are background-coloured) with the light contrast edge line.
func TestViewerDisplayModes(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "box"))
	vw := frontView(boxCentre)
	face := lambert(solid, [3]float64{0, 0, 1})
	row := frameSize/2 + int(2.5*pxPerMM) // z = 0, the bottom front edge

	require.Empty(t, v.run(t, "display", "shaded"))
	v.draw(t, vw)
	f := v.render(t)
	near(t, face, f.at(frameSize/2, frameSize/2), "shaded face")
	require.Equal(t, clearRGB, f.at(frameSize/2, row), "no edge line in shaded")

	require.Empty(t, v.run(t, "display", "shaded-edges"))
	f = v.render(t)
	near(t, face, f.at(frameSize/2, frameSize/2), "shaded-edges face")
	found := false
	for dy := -1; dy <= 1; dy++ {
		found = found || near2(edge, f.at(frameSize/2, row+dy))
	}
	require.True(t, found, "edge line missing in shaded-edges")

	require.Empty(t, v.run(t, "display", "wireframe"))
	f = v.render(t)
	// The face centre lies on the diagonals, so probe off them.
	require.Equal(t, clearRGB, f.at(frameSize/2+20, frameSize/2+14), "wireframe has no surface")
	bodyRGB := [3]byte{159, 191, 223} // the solid colour 0.625, 0.75, 0.875 in 8-bit
	found = false
	for dy := -1; dy <= 1; dy++ {
		found = found || near2(bodyRGB, f.at(frameSize/2, row+dy))
	}
	require.True(t, found, "body-coloured line missing in wireframe")

	require.Empty(t, v.run(t, "display", "hidden-line"))
	f = v.render(t)
	require.Equal(t, clearRGB, f.at(frameSize/2+20, frameSize/2+14), "hidden-line surfaces are background")
	found = false
	for dy := -1; dy <= 1; dy++ {
		found = found || near2([3]byte{223, 223, 223}, f.at(frameSize/2, row+dy))
	}
	require.True(t, found, "contrast edge line missing in hidden-line")

	require.NotEmpty(t, v.run(t, "display", "nope"))
	v.requireNoPanics(t)
}

// TestViewerHiddenLineRemovesBackEdges catches hidden-line drawing the lines
// behind a body: in the front view the box's back-top edge projects to the same
// row as the front-top edge, so look from the top-front instead, where the
// bottom-back edge is hidden behind the body and has no line pixels, but in
// wireframe it does.
func TestViewerHiddenLineRemovesBackEdges(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "box"))
	// From above and in front (eye at +Z and -Y), the bottom-back edge
	// (y = 10, z = 0) lies behind the body. Orthographic view direction
	// (0, 1, -1)/sqrt2: screen right is +X, screen up (0, 1, 1)/sqrt2.
	vw := ortho([3]float64{boxCentre[0], boxCentre[1] - 50, boxCentre[2] + 50}, boxCentre)
	probe := func(y, z float64) (int, int) {
		d := [2]float64{y - boxCentre[1], z - boxCentre[2]}
		up := (d[0] + d[1]) / 1.4142135623730951
		return frameSize / 2, frameSize/2 - int(up*pxPerMM+0.5)
	}
	x, y := probe(10, 0)

	has := func(f frame, want [3]byte) bool {
		for dy := -1; dy <= 1; dy++ {
			if near2(want, f.at(x, y+dy)) {
				return true
			}
		}
		return false
	}
	require.Empty(t, v.run(t, "display", "hidden-line"))
	v.draw(t, vw)
	require.False(t, has(v.render(t), [3]byte{223, 223, 223}), "hidden edge drawn through the body")
	require.Empty(t, v.run(t, "display", "wireframe"))
	require.True(t, has(v.render(t), [3]byte{159, 191, 223}), "wireframe shows the back edge")
}

// TestViewerBodyAppearance catches per-body state that does not reach the
// screen: two bodies side by side show their own colours, hiding the first shows
// the background where it was, the background command recolours the clear
// colour, and the page state lists both bodies.
func TestViewerBodyAppearance(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "box"))
	v.addBody(t, corpus(t, "plate-hole"), "plate")
	bodies := v.bodies(t)
	require.Len(t, bodies, 2)
	require.Equal(t, "plate", bodies[1].Name)
	require.True(t, bodies[0].Visible && bodies[1].Visible)

	// View from above and in front at 45 degrees onto the point (10, 5, 5) of the
	// box's top face, which stands 1 mm above the plate's top. Screen right is
	// +X and screen up is (0, 1, 1)/sqrt2, so the top face's view-space normal
	// is (0, 1/sqrt2, 1/sqrt2).
	n := [3]float64{0, 1 / math.Sqrt2, 1 / math.Sqrt2}
	require.Empty(t, v.run(t, "body-color", "0 #ff0000"))
	v.draw(t, ortho([3]float64{10, -50, 60}, [3]float64{10, 5, 5}))
	f := v.render(t)
	near(t, lambert([3]float64{1, 0, 0}, n), f.at(frameSize/2, frameSize/2), "red box top")

	// Hidden, the box lets the plate behind it show, in the palette's second colour.
	require.Empty(t, v.run(t, "body-visible", "0 0"))
	f = v.render(t)
	near(t, lambert([3]float64{0.875, 0.625, 0.5}, n), f.at(frameSize/2, frameSize/2), "plate behind the hidden box")

	require.Empty(t, v.run(t, "background", "#ffffff"))
	f = v.render(t)
	require.Equal(t, [3]byte{255, 255, 255}, f.at(4, 4))
	require.False(t, v.bodies(t)[0].Visible)
	v.requireNoPanics(t)
}
