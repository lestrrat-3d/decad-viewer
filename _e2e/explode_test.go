package e2e_test

import (
	"encoding/json"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

// explodeProbes are probe pixels of the top-down view centred on (10, 0), 8 px
// per mm. With the box and the plate exploded radially by 1 the box moves by
// (-10, -10, 0) and the plate by (0, 0, -0.5): (5, -5) is column 88, row 168,
// over the moved box only, and (15, 5) is column 168, row 88, over the plate
// only. Assembled, the box covers (15, 5) and nothing is at (5, -5).
var explodeProbes = struct{ movedBox, plateOnly [2]int }{movedBox: [2]int{88, 168}, plateOnly: [2]int{168, 88}}

// TestViewerExplode catches an offset that never reaches the GPU: assembled,
// the box top is at (15, 5) and the clear colour at the moved box's place;
// exploded, the moved box top shows at (5, -5) and the plate top, in its palette
// colour, at (15, 5); assembled again, the clear colour is back.
func TestViewerExplode(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "box"))
	v.addBody(t, corpus(t, "plate-hole"), "plate")
	v.draw(t, topDown(0, 5))
	up := [3]float64{0, 0, 1}
	boxTop, plateTop := lambert(solid, up), lambert([3]float64{0.875, 0.625, 0.5}, up)
	mb, po := explodeProbes.movedBox, explodeProbes.plateOnly

	f := v.render(t)
	require.Equal(t, clearRGB, f.at(mb[0], mb[1]), "assembled: nothing at the moved place")
	near(t, boxTop, f.at(po[0], po[1]), "assembled: the box covers the plate probe")

	require.Empty(t, v.run(t, "explode", "1"))
	f = v.render(t)
	near(t, boxTop, f.at(mb[0], mb[1]), "exploded: the box at its new place")
	near(t, plateTop, f.at(po[0], po[1]), "exploded: the plate where the box was")

	require.Empty(t, v.run(t, "explode", "0"))
	f = v.render(t)
	require.Equal(t, clearRGB, f.at(mb[0], mb[1]), "assembled again")
	v.requireNoPanics(t)
}

// TestAppExplode catches page controls that do not reach the viewer: moving the
// slider sets the factor and shows it, the axis menu sets the direction, and
// the box list stays intact.
func TestAppExplode(t *testing.T) {
	a := openApp(t, "box", "plate-hole")
	a.eval(t, `(() => { const r = document.getElementById("explode-factor");
		r.value = "1.5"; r.dispatchEvent(new Event("input", {bubbles: true})); })()`, nil)
	require.NoError(t, chromedp.Run(a.ctx, chromedp.SetValue("#explode-axis", "x", chromedp.ByID)))
	a.eval(t, `(() => { const s = document.getElementById("explode-axis");
		s.dispatchEvent(new Event("change", {bubbles: true})); })()`, nil)

	var st struct {
		Explode struct {
			Factor float64 `json:"factor"`
			Axis   string  `json:"axis"`
		} `json:"explode"`
	}
	text := ""
	a.eval(t, `decadViewer.state()`, &text)
	require.NoError(t, json.Unmarshal([]byte(text), &st))
	require.Equal(t, 1.5, st.Explode.Factor)
	require.Equal(t, "x", st.Explode.Axis)
	require.Equal(t, "×1.5", a.text(t, "#explode-value"))
	require.Len(t, a.state(t).Bodies, 2)
}

// TestViewerExplodeModeSection catches a section that cuts the exploded scene or
// is lost by it: with the section on at z = 2.5 the plate shows the flat cap
// colour at (15, 5); in the exploded view the section is off, so the box top
// and the plate top show uncut; leaving the mode brings the cap back.
func TestViewerExplodeModeSection(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "box"))
	v.addBody(t, corpus(t, "plate-hole"), "plate")
	require.Empty(t, v.run(t, "section-axis", "z"))
	require.Empty(t, v.run(t, "section-offset", "2.5"))
	require.Empty(t, v.run(t, "section", "on"))
	v.draw(t, topDown(0, 5))
	up := [3]float64{0, 0, 1}
	boxTop, plateTop := lambert(solid, up), lambert([3]float64{0.875, 0.625, 0.5}, up)
	mb, po := explodeProbes.movedBox, explodeProbes.plateOnly

	near(t, capRGB, v.render(t).at(po[0], po[1]), "assembled and cut: cap")
	require.Empty(t, v.run(t, "explode", "1"))
	f := v.render(t)
	near(t, boxTop, f.at(mb[0], mb[1]), "exploded: the box is not cut")
	near(t, plateTop, f.at(po[0], po[1]), "exploded: the plate is not cut")
	require.NotEmpty(t, v.run(t, "section", "off"), "the section commands are refused in the mode")
	require.Empty(t, v.run(t, "explode", "0"))
	near(t, capRGB, v.render(t).at(po[0], po[1]), "left the mode: the cap is back")
	v.requireNoPanics(t)
}

// TestAppExplodeMode catches a mode with no cue or with live controls: the
// slider shows the banner and disables the section and distance controls, a
// click on the banner's exit button leaves the mode, hides the banner and
// enables them again, and the section state set before the mode is still there.
func TestAppExplodeMode(t *testing.T) {
	a := openApp(t, "box", "plate-hole")
	disabled := func(id string) bool {
		var d bool
		a.eval(t, `document.getElementById("`+id+`").disabled`, &d)
		return d
	}
	hidden := func() bool {
		var h bool
		a.eval(t, `document.getElementById("explode-banner").hidden`, &h)
		return h
	}
	a.click(t, "#section-on")
	require.True(t, hidden())
	require.False(t, disabled("btn-section"))

	a.eval(t, `(() => { const r = document.getElementById("explode-factor");
		r.value = "1"; r.dispatchEvent(new Event("input", {bubbles: true})); })()`, nil)
	require.False(t, hidden(), "the banner shows in the mode")
	for _, id := range []string{"btn-section", "btn-distance", "section-on", "section-offset", "plane-add", "section-animate"} {
		require.True(t, disabled(id), id)
	}
	require.Contains(t, a.text(t, "#explode-banner"), "Exit")

	a.click(t, "#explode-exit")
	require.Equal(t, 0.0, a.explodeFactor(t))
	require.True(t, hidden())
	for _, id := range []string{"btn-section", "btn-distance", "section-on", "section-offset", "plane-add", "section-animate"} {
		require.False(t, disabled(id), id)
	}
	require.True(t, a.state(t).Section.On, "the section is still on")
}

func (a *appPage) explodeFactor(t *testing.T) float64 {
	t.Helper()
	var text string
	a.eval(t, `decadViewer.state()`, &text)
	var st struct {
		Explode struct {
			Factor float64 `json:"factor"`
		} `json:"explode"`
	}
	require.NoError(t, json.Unmarshal([]byte(text), &st))
	return st.Explode.Factor
}
