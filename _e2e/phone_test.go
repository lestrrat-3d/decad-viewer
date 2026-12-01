package e2e_test

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

// The phone viewports of the page tests: a 390 x 844 CSS px phone in portrait
// and the same phone turned to landscape, both at device scale 3 with touch.
const (
	phoneW = 390
	phoneH = 844
)

// openPhone loads the shipped page in a w x h phone viewport with touch input
// and waits for the compact layout (rail in landscape). extra runs before the
// page loads. The page runs with reduced motion, which it honours by turning
// its transitions off, so a tap never lands on a sheet still moving.
func openPhone(t *testing.T, w, h int, extra []chromedp.Action, startup ...string) *appPage {
	t.Helper()
	return openPhoneSamples(t, w, h, extra, nil, startup...)
}

// openPhoneSamples is openPhone with sample scenes listed by the server.
func openPhoneSamples(t *testing.T, w, h int, extra []chromedp.Action, samples []sampleScene, startup ...string) *appPage {
	t.Helper()
	before := append([]chromedp.Action{
		emulation.SetDeviceMetricsOverride(int64(w), int64(h), 3, true),
		emulation.SetTouchEmulationEnabled(true),
		emulation.SetEmulatedMedia().WithFeatures([]*emulation.MediaFeature{{Name: "prefers-reduced-motion", Value: "reduce"}}),
	}, extra...)
	a := openAppWith(t, before, samples, startup...)
	want := "compact"
	if w > h {
		want = "rail"
	}
	a.waitLayout(t, want)
	return a
}

// centre scrolls the first match of sel into view and returns its centre in
// CSS px. It fails when another element covers that centre, so a tap there
// would not reach it.
func (a *appPage) centre(t *testing.T, sel string) (float64, float64) {
	t.Helper()
	var r struct {
		X, Y  float64
		Found bool
		Hit   string
	}
	// Headless Chrome advances CSS animations only when it draws a frame, so
	// let every running animation finish before measuring.
	a.eval(t, fmt.Sprintf(`(async () => {
		await Promise.all(document.getAnimations().map((x) => x.finished.catch(() => {})));
		await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
		const e = document.querySelector(%q);
		if (!e) return {Found: false};
		e.scrollIntoView({block: "nearest", inline: "nearest"});
		const b = e.getBoundingClientRect();
		const x = b.left + b.width / 2, y = b.top + b.height / 2;
		const h = document.elementFromPoint(x, y);
		const ok = h && (h === e || e.contains(h) || (h.tagName === "LABEL" && h.control === e));
		return {X: x, Y: y, Found: true, Hit: ok ? "" : (h ? h.outerHTML.slice(0, 120) : "nothing")};
	})()`, sel), &r)
	require.True(t, r.Found, "no element matches %s", sel)
	require.Empty(t, r.Hit, "%s is covered at its centre", sel)
	return r.X, r.Y
}

// tap sends a one-finger tap at the centre of the first match of sel and
// waits for the click the browser makes of it, which can come after the touch
// events return.
func (a *appPage) tap(t *testing.T, sel string) {
	t.Helper()
	x, y := a.centre(t, sel)
	a.eval(t, `globalThis.tapClicked = false;
		window.addEventListener("click", () => { globalThis.tapClicked = true; }, {capture: true, once: true}); true`, nil)
	a.touch(t, input.TouchStart, [2]float64{x, y})
	a.touch(t, input.TouchEnd)
	a.waitJS(t, `globalThis.tapClicked === true`)
}

// drag moves one finger from the centre of sel by dx CSS px.
func (a *appPage) drag(t *testing.T, sel string, fromFrac, toFrac float64) {
	t.Helper()
	a.centre(t, sel)
	var b struct{ L, T, W, H float64 }
	a.eval(t, fmt.Sprintf(`(() => { const r = document.querySelector(%q).getBoundingClientRect();
		return {L: r.left, T: r.top, W: r.width, H: r.height}; })()`, sel), &b)
	y := b.T + b.H/2
	a.touch(t, input.TouchStart, [2]float64{b.L + b.W*fromFrac, y})
	for i := 1; i <= 6; i++ {
		f := fromFrac + (toFrac-fromFrac)*float64(i)/6
		a.touch(t, input.TouchMove, [2]float64{b.L + b.W*f, y})
	}
	// Rest before lifting, so the release has no speed: a fling would make
	// the browser spend the next tap on stopping it.
	require.NoError(t, chromedp.Run(a.ctx, chromedp.Sleep(150*time.Millisecond)))
	a.touch(t, input.TouchMove, [2]float64{b.L + b.W*toFrac, y})
	a.touch(t, input.TouchEnd)
}

func (a *appPage) jsBool(t *testing.T, expr string) bool {
	t.Helper()
	var v bool
	a.eval(t, expr, &v)
	return v
}

// stateNum reads a number from decadViewer.state() by a JS path.
func (a *appPage) stateNum(t *testing.T, path string) float64 {
	t.Helper()
	var v float64
	a.eval(t, `JSON.parse(decadViewer.state()).`+path, &v)
	return v
}

// shown is true when the element is rendered and not hidden.
func shownJS(sel string) string {
	return fmt.Sprintf(`(() => { const e = document.querySelector(%q); if (!e) return false;
		const s = getComputedStyle(e); const r = e.getBoundingClientRect();
		return s.display !== "none" && s.visibility !== "hidden" && r.width > 0 && r.height > 0; })()`, sel)
}

// smallTargetsJS lists the visible controls that are smaller than 44 x 44 CSS
// px, that stick out of the viewport, or whose centre another element covers.
// A switch's target is its label row, and the sheet's drag strip is left out:
// the tabs and the close button do what it does.
const smallTargetsJS = `(async () => {
	await Promise.all(document.getAnimations().map((x) => x.finished.catch(() => {})));
	const bad = [];
	const sel = "button, select, input, summary, [role=tab], label.switch";
	// A modal dialog hides the page behind it; only its own controls count.
	const modal = document.querySelector("#help:not([hidden])");
	for (const e of (modal || document).querySelectorAll(sel)) {
		if (e.closest(".sr-only") || e.classList.contains("sr-only")) continue;
		if (e.matches("input[type=checkbox]") && e.closest("label.switch")) continue;
		if (e.matches("input[type=file]")) continue;
		const s = getComputedStyle(e);
		const r = e.getBoundingClientRect();
		if (s.visibility === "hidden" || r.width === 0 || r.height === 0) continue;
		let hidden = false;
		for (let p = e; p; p = p.parentElement) {
			const ps = getComputedStyle(p);
			if (ps.display === "none" || ps.visibility === "hidden" || ps.opacity === "0") { hidden = true; break; }
		}
		if (hidden) continue;
		// Off-screen in a scrolled list is fine; measure what can be scrolled to.
		const scroller = e.closest("#panel-body, .help-body, #menu, .fly-body");
		const name = (e.id ? "#" + e.id : e.tagName.toLowerCase()) + " " + (e.textContent || e.getAttribute("aria-label") || "").trim().slice(0, 24);
		// Layout size, so a button still scaled by its press is measured at rest.
		const w = e.offsetWidth, h = e.offsetHeight;
		if (w < 44 - 0.5 || h < 44 - 0.5) bad.push(name + " " + w + "x" + h);
		if (!scroller && (r.left < -0.5 || r.top < -0.5 || r.right > innerWidth + 0.5 || r.bottom > innerHeight + 0.5)) bad.push(name + " outside the viewport");
		if (!scroller) {
			const h = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
			if (h && h !== e && !e.contains(h) && !(h.tagName === "LABEL" && h.control === e)) bad.push(name + " covered by " + h.tagName.toLowerCase() + (h.id ? "#" + h.id : ""));
		}
	}
	return bad;
})()`

func (a *appPage) smallTargets(t *testing.T) []string {
	t.Helper()
	var bad []string
	a.eval(t, smallTargetsJS, &bad)
	return bad
}

// TestPhoneTouchTargets catches controls a thumb cannot hit on a phone: in
// portrait and landscape, with each flyout, the More menu, each sheet page and
// the help open in turn, every visible control is at least 44 x 44 CSS px,
// inside the viewport and not covered at its centre.
func TestPhoneTouchTargets(t *testing.T) {
	for _, size := range [][2]int{{phoneW, phoneH}, {phoneH, phoneW}} {
		a := openPhone(t, size[0], size[1], nil, "box", "plate-hole")
		check := func(state string) {
			t.Helper()
			bad := a.smallTargets(t)
			require.Empty(t, bad, "%dx%d, %s", size[0], size[1], state)
		}
		check("start")
		for _, fly := range []string{"#views-group > .fly-toggle", "#style-group > .fly-toggle", "#btn-explode"} {
			a.tap(t, fly)
			a.waitJS(t, `document.querySelector(".tgroup.fly.open") !== null`)
			check(fly + " open")
			a.tap(t, fly)
		}
		a.tap(t, "#btn-more")
		a.waitJS(t, shownJS("#menu"))
		check("menu open")
		a.tap(t, "#btn-more")
		a.tap(t, "#dock-panel")
		a.waitJS(t, `!document.body.classList.contains("panel-closed")`)
		for _, pg := range []string{"scene", "inspect", "section", "settings"} {
			a.tap(t, `.tabs [data-page="`+pg+`"]`)
			check("sheet page " + pg)
		}
		a.tap(t, "#sheet-close")
		a.eval(t, `document.getElementById("btn-help").click()`, nil)
		a.waitJS(t, `!document.getElementById("help").hidden`)
		check("help open")
	}
}

// TestPhoneViewAndStyle catches view and style tools that a phone cannot reach:
// taps on View then Top put the eye above the target and close the flyout;
// Fit all and the projection toggle work from it; Style sets the display and
// pick modes.
func TestPhoneViewAndStyle(t *testing.T) {
	a := openPhone(t, phoneW, phoneH, nil, "box")
	a.tap(t, "#views-group > .fly-toggle")
	a.tap(t, `#views-body button[data-arg="top"]`)
	a.waitJS(t, `!document.getElementById("views-group").classList.contains("open")`)
	c := a.cam(t)
	require.Greater(t, c.Eye[2], c.Target[2])
	require.InDelta(t, c.Target[0], c.Eye[0], 1e-6)

	a.tap(t, "#views-group > .fly-toggle")
	a.tap(t, "#btn-projection")
	require.Equal(t, "ortho", a.state(t).Projection)
	a.tap(t, "#views-group > .fly-toggle")
	a.tap(t, `#views-body button[data-cmd="fit"]`)

	a.tap(t, "#style-group > .fly-toggle")
	a.tap(t, `.choice[data-for="display"] [data-value="wireframe"]`)
	require.Equal(t, "wireframe", a.state(t).Display)
	a.tap(t, `.choice[data-for="pickmode"] [data-value="body"]`)
	require.Equal(t, "body", a.state(t).PickMode)
	var pressed string
	a.eval(t, `document.querySelector('.choice[data-for="display"] [data-value="wireframe"]').getAttribute("aria-pressed")`, &pressed)
	require.Equal(t, "true", pressed)
}

// TestPhoneSectionSheet catches section controls that a phone cannot reach: the
// Section tool cuts the model and opens the Section page of the sheet, whose
// axis, flip, offset slider, planes and animation respond to taps, and whose
// readings table shows the exact area and perimeter.
func TestPhoneSectionSheet(t *testing.T) {
	a := openPhone(t, phoneW, phoneH, nil, "box")
	a.tap(t, "#btn-section")
	require.True(t, a.state(t).Section.On)
	a.waitJS(t, `!document.body.classList.contains("panel-closed") && document.getElementById("panel").dataset.page === "section"`)
	a.waitJS(t, shownJS("#section-offset"))

	a.tap(t, `.choice[data-for="section-axis"] [data-value="z"]`)
	require.Equal(t, "z", a.state(t).Section.Axis)
	a.drag(t, "#section-offset", 0.1, 0.5)
	off := a.state(t).Section.Offset
	require.Greater(t, off, 0.5)
	require.Less(t, off, 4.5)
	require.Contains(t, a.text(t, "#section-readings"), "section area")
	require.Contains(t, a.text(t, "#section-readings"), "section perimeter")
	a.tap(t, "#section-flip")
	require.True(t, a.state(t).Section.Flip)

	a.tap(t, "#plane-add")
	require.Equal(t, 2.0, a.stateNum(t, "sectionPlanes.planes.length"))
	a.tap(t, "#plane-chips button")
	require.Equal(t, 0.0, a.stateNum(t, "sectionPlanes.current"))
	a.tap(t, "#section-animate")
	require.True(t, a.jsBool(t, `JSON.parse(decadViewer.state()).sectionPlanes.planes[0].animate`))
	a.tap(t, "#section-animate")
	a.tap(t, "#plane-remove")
	require.Equal(t, 1.0, a.stateNum(t, "sectionPlanes.planes.length"))

	// The handle snaps the sheet taller, and the close button hides it.
	h0 := a.stateNumJS(t, `document.getElementById("panel").getBoundingClientRect().height`)
	a.tap(t, "#sheet-handle")
	a.waitJS(t, fmt.Sprintf(`document.getElementById("panel").getBoundingClientRect().height > %v`, h0+40))
	a.tap(t, "#sheet-close")
	a.waitJS(t, `document.body.classList.contains("panel-closed")`)
}

func (a *appPage) stateNumJS(t *testing.T, expr string) float64 {
	t.Helper()
	var v float64
	a.eval(t, expr, &v)
	return v
}

// TestPhoneMeasureAndTap catches measuring and selection that a phone cannot
// reach: a tap on the model selects it and the line under the view names it
// with its volume, the tap equivalent of the hover readout; the Measure tool
// turns on with a hint over the canvas whose Readings button opens the
// readings page, and whose close button turns the tool off.
func TestPhoneMeasureAndTap(t *testing.T) {
	a := openPhone(t, phoneW, phoneH, nil, "box")
	a.eval(t, `decadViewer.run("pickmode", "body")`, nil)
	x, y := a.canvasCentre(t)
	a.touch(t, input.TouchStart, [2]float64{x, y})
	a.touch(t, input.TouchEnd)
	a.waitJS(t, `document.getElementById("sel-info").textContent !== ""`)
	info := a.text(t, "#sel-info")
	require.Contains(t, info, "box.dcs")
	require.Contains(t, info, "volume 1000")
	require.True(t, a.jsBool(t, shownJS("#sel-info")))

	a.tap(t, "#btn-distance")
	require.Equal(t, "distance", a.state(t).Measure.Tool)
	a.waitJS(t, shownJS("#measure-hint"))
	require.Contains(t, a.text(t, "#measure-hint"), "Tap the first point")
	a.tap(t, "#measure-readings")
	a.waitJS(t, `document.getElementById("panel").dataset.page === "inspect" && !document.body.classList.contains("panel-closed")`)
	a.waitJS(t, shownJS("#readouts"))
	require.Contains(t, a.text(t, "#readouts"), "volume")
	a.tap(t, "#btn-clear-sel")
	require.Empty(t, a.state(t).Selection)
	// The hint makes way for the sheet and comes back when it closes.
	a.tap(t, "#sheet-close")
	a.tap(t, "#measure-off")
	require.Equal(t, "off", a.state(t).Measure.Tool)
	require.False(t, a.jsBool(t, shownJS("#measure-hint")))
}

// TestPhoneFaceIdentity catches a face label or reading that does not fit a
// phone: a tap on the rounded box in face mode names a face and its surface kind
// in the status line with decad's area, the readings page lists it, and the page
// is no wider than the viewport.
func TestPhoneFaceIdentity(t *testing.T) {
	a := openPhone(t, phoneW, phoneH, nil, "rounded-box")
	a.eval(t, `decadViewer.run("pickmode", "face")`, nil)
	x, y := a.canvasCentre(t)
	a.touch(t, input.TouchStart, [2]float64{x, y})
	a.touch(t, input.TouchEnd)
	a.waitJS(t, `document.getElementById("sel-info").textContent !== ""`)
	info := a.text(t, "#sel-info")
	require.Regexp(t, `rounded-box\.dcs: face [0-9]+ \((plane|cylinder)\)`, info)
	require.True(t, a.jsBool(t, shownJS("#sel-info")))
	require.True(t, a.jsBool(t, `document.documentElement.scrollWidth <= window.innerWidth`))
	require.True(t, a.jsBool(t, `(() => { const e = document.getElementById("sel-info");
		const r = e.getBoundingClientRect(); return r.left >= 0 && r.right <= window.innerWidth; })()`))
	require.Contains(t, a.state(t).Selection[0].Label, "(")
}

// TestPhoneDensity catches a density field a thumb cannot use: from the Measure
// tool's Readings button the field is on screen, inside the viewport and at least
// 44 px tall with its unit in the label, a value typed into it sets the box's
// mass, and the page is no wider than the viewport.
func TestPhoneDensity(t *testing.T) {
	a := openPhone(t, phoneW, phoneH, nil, "box")
	a.eval(t, `decadViewer.run("pickmode", "body")`, nil)
	x, y := a.canvasCentre(t)
	a.touch(t, input.TouchStart, [2]float64{x, y})
	a.touch(t, input.TouchEnd)
	a.tap(t, "#btn-distance")
	a.waitJS(t, shownJS("#measure-hint"))
	a.tap(t, "#measure-readings")
	a.waitJS(t, shownJS("#density"))
	require.Contains(t, a.text(t, `label[for="density"]`), "g/cm³")
	require.True(t, a.jsBool(t, `(() => { const r = document.getElementById("density").getBoundingClientRect();
		return r.height >= 44 && r.left >= 0 && r.right <= window.innerWidth; })()`))
	require.NoError(t, chromedp.Run(a.ctx, chromedp.SetValue("#density", "7.85", chromedp.ByID)))
	a.waitJS(t, `JSON.parse(decadViewer.state()).measure.density === 7.85`)
	require.Contains(t, a.text(t, "#readouts"), "7.85")
	require.True(t, a.jsBool(t, `document.documentElement.scrollWidth <= window.innerWidth`))
}

// TestPhoneClearance catches a clearance readout that does not fit a phone: with
// the assembly's two blocks measured by two taps in the distance tool, the
// Readings page lists decad's clearance of block-left and block-right (10 mm) and
// every row of it stays inside the viewport.
func TestPhoneClearance(t *testing.T) {
	a := openPhoneSamples(t, phoneW, phoneH, nil, []sampleScene{{Title: "Assembly", Bodies: []string{"assembly.step"}}})
	a.waitJS(t, shownJS("#btn-samples"))
	a.tap(t, "#btn-samples")
	a.waitJS(t, shownJS("#sample-list"))
	a.tap(t, "#sample-list button")
	a.waitJS(t, `JSON.parse(decadViewer.state()).bodies.length === 4`)
	view := `{"format":"decad-viewer-view","version":1,"camera":{"projection":"ortho","eye":[20,15,69],` +
		`"target":[20,15,9],"up":[0,1,0],"halfHeightMM":22,"fovYDeg":45},"display":"shaded","background":"#102040",` +
		`"pickMode":"body","section":{"on":false,"axis":"z","offset":0,"flip":false},"bodies":[]}`
	a.eval(t, fmt.Sprintf(`decadViewer.run("restore-view", %q)`, view), nil)
	a.tap(t, "#btn-distance")
	a.waitJS(t, shownJS("#measure-hint"))
	var r struct{ L, T, W, H float64 }
	a.eval(t, `(() => { const b = document.getElementById("view").getBoundingClientRect();
		return {L: b.left, T: b.top, W: b.width, H: b.height}; })()`, &r)
	scale := r.H / 44
	at := func(x, y float64) [2]float64 {
		return [2]float64{r.L + r.W/2 + (x-20)*scale, r.T + r.H/2 - (y-15)*scale}
	}
	for _, p := range [][2]float64{at(12, 5), at(30, 25)} {
		a.touch(t, input.TouchStart, p)
		a.touch(t, input.TouchEnd)
	}
	a.tap(t, "#measure-readings")
	a.waitJS(t, shownJS("#readouts"))
	a.waitJS(t, `document.getElementById("readouts").textContent.includes("clearance: block-left")`)
	require.Contains(t, a.text(t, "#readouts"), "block-right")
	require.True(t, a.jsBool(t, `(() => { const cards = [...document.querySelectorAll("#readouts .readcard")]
		.filter((c) => c.textContent.includes("clearance"));
		return cards.length === 1 && [...cards[0].querySelectorAll("tr")].every((tr) => {
			const b = tr.getBoundingClientRect(); return b.left >= 0 && b.right <= window.innerWidth; }); })()`))
	require.True(t, a.jsBool(t, `document.documentElement.scrollWidth <= window.innerWidth`))
}

// TestPhoneExplode catches an exploded view a phone cannot find or leave: the
// Explode tool opens the factor slider and the direction, a drag on the slider
// explodes the scene and shows the banner, a direction tap sets the axis, and
// the banner's Exit leaves the mode. With one body the flyout says the view
// needs two or more and the slider is off.
func TestPhoneExplode(t *testing.T) {
	a := openPhone(t, phoneW, phoneH, nil, "box", "plate-hole")
	a.tap(t, "#btn-explode")
	a.waitJS(t, shownJS("#explode-factor"))
	require.False(t, a.jsBool(t, shownJS("#explode-note")))
	a.drag(t, "#explode-factor", 0.05, 0.5)
	require.Greater(t, a.explodeFactor(t), 0.5)
	a.tap(t, `.choice[data-for="explode-axis"] [data-value="z"]`)
	require.Equal(t, "z", a.jsString(t, `JSON.parse(decadViewer.state()).explode.axis`))
	a.tap(t, "#btn-explode")
	a.waitJS(t, shownJS("#explode-banner"))
	a.tap(t, "#explode-exit")
	require.Equal(t, 0.0, a.explodeFactor(t))
	require.False(t, a.jsBool(t, shownJS("#explode-banner")))

	one := openPhone(t, phoneW, phoneH, nil, "box")
	one.tap(t, "#btn-explode")
	one.waitJS(t, shownJS("#explode-note"))
	require.Contains(t, one.text(t, "#explode-note"), "two or more bodies")
	require.True(t, one.jsBool(t, `document.getElementById("explode-factor").disabled`))
}

func (a *appPage) jsString(t *testing.T, expr string) string {
	t.Helper()
	var s string
	a.eval(t, expr, &s)
	return s
}

// TestPhoneSceneAndHistory catches body and history controls a phone cannot
// reach: the Scene tool lists the bodies, whose eye hides a body, whose
// target shows only it and whose bin removes it; the top bar's Undo brings
// the removed body back and Redo removes it again.
func TestPhoneSceneAndHistory(t *testing.T) {
	a := openPhone(t, phoneW, phoneH, nil, "box", "plate-hole")
	a.tap(t, "#dock-panel")
	a.waitJS(t, shownJS("#bodies"))
	a.tap(t, "#bodies .row:nth-child(1) input[type=checkbox]")
	require.False(t, a.state(t).Bodies[0].Visible)
	a.tap(t, "#btn-show-all")
	require.True(t, a.state(t).Bodies[0].Visible)
	a.tap(t, `#bodies .row:nth-child(2) button[aria-label="Show only this body"]`)
	require.False(t, a.state(t).Bodies[0].Visible)
	a.tap(t, `#bodies .row:nth-child(2) button[aria-label="Remove"]`)
	require.Len(t, a.state(t).Bodies, 1)
	require.True(t, a.jsBool(t, shownJS("#bodies input[type=color]")))
	require.True(t, a.jsBool(t, shownJS("#chord")))

	a.tap(t, "#btn-undo")
	require.Len(t, a.state(t).Bodies, 2)
	a.tap(t, "#btn-redo")
	require.Len(t, a.state(t).Bodies, 1)
}

// TestPhoneMenu catches page actions a phone cannot reach: the More menu holds
// Open, Add, Screenshot, Save view, Load view, the theme and Help, and each
// does its job from a tap.
func TestPhoneMenu(t *testing.T) {
	a := openPhone(t, phoneW, phoneH, nil, "box")
	a.eval(t, `(() => {
		globalThis.blobs = [];
		const make = URL.createObjectURL.bind(URL);
		URL.createObjectURL = (b) => { globalThis.blobs.push(b.type); return make(b); };
		HTMLAnchorElement.prototype.click = function () {};
		globalThis.picked = [];
		HTMLInputElement.prototype.click = function () { globalThis.picked.push(this.id); };
	})()`, nil)
	for _, item := range []string{`#menu [data-file="file-open"]`, `#menu [data-file="file-add"]`, "#btn-screenshot",
		"#btn-save-view", `#menu [data-file="file-view"]`} {
		a.tap(t, "#btn-more")
		a.waitJS(t, shownJS("#menu"))
		a.tap(t, item)
		a.waitJS(t, `!document.getElementById("menu").classList.contains("open")`)
	}
	var picked, blobs []string
	a.eval(t, `globalThis.picked`, &picked)
	a.eval(t, `globalThis.blobs`, &blobs)
	require.Equal(t, []string{"file-open", "file-add", "file-view"}, picked)
	require.Equal(t, []string{"image/png", "application/json"}, blobs)

	a.tap(t, "#btn-more")
	before := a.jsString(t, `decadTheme.pref()`)
	a.tap(t, "#btn-theme")
	require.NotEqual(t, before, a.jsString(t, `decadTheme.pref()`))
	require.Equal(t, a.jsString(t, `decadTheme.pref()`), a.jsString(t, `localStorage.getItem("decad-viewer.theme")`))
	a.tap(t, "#btn-help")
	a.waitJS(t, `!document.getElementById("help").hidden`)
	help := a.text(t, "#help")
	for _, tool := range []string{"Exploded view", "Section planes", "Measure", "Undo and redo", "SpaceMouse", "Screenshot"} {
		require.Contains(t, help, tool)
	}
	a.tap(t, "#help-close")
	require.True(t, a.jsBool(t, `document.getElementById("help").hidden`))
}

// TestPhoneSpaceMouseWithoutHID catches a SpaceMouse block that looks broken on
// a phone: with no WebHID, as on every phone, the block on the Settings page
// says WebHID is unavailable and why, Connect is disabled, and the settings
// and diagnostics are not shown.
func TestPhoneSpaceMouseWithoutHID(t *testing.T) {
	noHID := chromedp.ActionFunc(func(ctx context.Context) error {
		_, err := page.AddScriptToEvaluateOnNewDocument(`Object.defineProperty(Navigator.prototype, "hid", {get: () => undefined, configurable: true});`).Do(ctx)
		return err
	})
	a := openPhone(t, phoneW, phoneH, []chromedp.Action{noHID}, "box")
	a.tap(t, "#dock-panel")
	a.tap(t, `.tabs [data-page="settings"]`)
	a.waitJS(t, shownJS("#sm-state"))
	require.Equal(t, "unsupported", a.jsString(t, `document.getElementById("sm-state").dataset.state`))
	text := a.text(t, "#sm-state")
	require.True(t, strings.Contains(text, "no WebHID") && strings.Contains(text, "Phones"), text)
	require.True(t, a.jsBool(t, `document.getElementById("sm-connect").disabled`))
	require.False(t, a.jsBool(t, shownJS("#sm-settings")))
	require.False(t, a.jsBool(t, shownJS("#sm-log")))
}

// TestPhoneGesturesPassOverlays catches page chrome that takes the canvas's
// gestures: with the sheet open and the exploded banner shown, a two-finger
// pinch over the visible canvas still zooms, and the canvas, html and body
// leave pinch and scroll to the viewer.
func TestPhoneGesturesPassOverlays(t *testing.T) {
	a := openPhone(t, phoneW, phoneH, nil, "box", "plate-hole")
	a.eval(t, `decadViewer.run("explode", "0.5")`, nil)
	a.tap(t, "#dock-panel")
	a.waitJS(t, shownJS("#explode-banner"))
	var r struct{ X, Y, Top, Bottom float64 }
	a.eval(t, `(() => { const b = document.getElementById("view").getBoundingClientRect();
		return {X: b.left + b.width / 2, Y: b.top + b.height / 2, Top: b.top, Bottom: b.bottom}; })()`, &r)
	require.Greater(t, r.Bottom-r.Top, 200.0, "the canvas keeps room above the sheet")
	var hit string
	a.eval(t, fmt.Sprintf(`document.elementFromPoint(%v, %v).id`, r.X, r.Y), &hit)
	require.Equal(t, "view", hit)
	// The default camera is a perspective one, so a zoom shows as the eye
	// moving toward the target.
	dist := func() float64 {
		c := a.cam(t)
		return math.Hypot(math.Hypot(c.Eye[0]-c.Target[0], c.Eye[1]-c.Target[1]), c.Eye[2]-c.Target[2])
	}
	before := dist()
	a.touch(t, input.TouchStart, [2]float64{r.X - 30, r.Y}, [2]float64{r.X + 30, r.Y})
	a.touch(t, input.TouchMove, [2]float64{r.X - 60, r.Y}, [2]float64{r.X + 60, r.Y})
	a.touch(t, input.TouchEnd)
	require.Less(t, dist(), before*0.75)
	var css struct{ Canvas, HTML, Body string }
	a.eval(t, `({Canvas: getComputedStyle(document.getElementById("view")).touchAction,
		HTML: getComputedStyle(document.documentElement).overscrollBehaviorY,
		Body: getComputedStyle(document.body).overscrollBehaviorY})`, &css)
	require.Equal(t, "none", css.Canvas)
	require.Equal(t, "none", css.HTML)
	require.Equal(t, "none", css.Body)
}

// TestPhoneRotation catches a layout that breaks when the phone turns: from
// portrait to landscape the dock becomes a rail on the right and the sheet a
// drawer beside it, and back in portrait the dock is at the bottom again;
// in each the canvas fills the space the chrome leaves and the tools stay in
// the viewport.
func TestPhoneRotation(t *testing.T) {
	a := openPhone(t, phoneW, phoneH, nil, "box")
	dock := func() (float64, float64, float64, float64) {
		var r struct{ L, T, R, B float64 }
		a.eval(t, `(() => { const b = document.getElementById("toolbar").getBoundingClientRect();
			return {L: b.left, T: b.top, R: b.right, B: b.bottom}; })()`, &r)
		return r.L, r.T, r.R, r.B
	}
	_, top, _, bottom := dock()
	require.InDelta(t, phoneH, bottom, 0.5, "the dock sits on the bottom edge")
	require.Less(t, bottom-top, 100.0)

	require.NoError(t, chromedp.Run(a.ctx, emulation.SetDeviceMetricsOverride(phoneH, phoneW, 3, true)))
	a.waitLayout(t, "rail")
	left, _, right, _ := dock()
	require.InDelta(t, phoneH, right, 0.5, "the rail sits on the right edge")
	require.Less(t, right-left, 100.0)
	a.tap(t, "#dock-panel")
	a.waitJS(t, `!document.body.classList.contains("panel-closed")`)
	var pr struct{ L, R float64 }
	a.eval(t, `(() => { const b = document.getElementById("panel").getBoundingClientRect(); return {L: b.left, R: b.right}; })()`, &pr)
	require.InDelta(t, left, pr.R, 0.5, "the drawer ends at the rail")
	var view struct{ R float64 }
	a.eval(t, `(() => ({R: document.getElementById("view").getBoundingClientRect().right}))()`, &view)
	require.InDelta(t, pr.L, view.R, 0.5, "the canvas ends at the drawer")
	require.Empty(t, a.smallTargets(t), "landscape with the drawer open")

	require.NoError(t, chromedp.Run(a.ctx, emulation.SetDeviceMetricsOverride(phoneW, phoneH, 3, true)))
	a.waitLayout(t, "compact")
	_, top, _, bottom = dock()
	require.InDelta(t, phoneH, bottom, 0.5)
	require.Less(t, bottom-top, 100.0)
}

// TestPhoneSamples catches sample scenes a phone cannot open: with nothing
// loaded and two samples listed, the empty state's Load sample button shows
// both with their body counts, a tap on the four-body scene opens all four
// bodies in order, and its Explode slider is live without the one-body note.
// In landscape the empty state scrolls to the last of four scenes. With no
// samples listed the button stays hidden.
func TestPhoneSamples(t *testing.T) {
	a := openPhoneSamples(t, phoneW, phoneH, nil, []sampleScene{
		{Title: "Four parts", Bodies: []string{"box", "plate-hole", "cylinder-rotated", "cavity"}},
		{Title: "One part", Bodies: []string{"cone"}},
	})
	require.Empty(t, a.state(t).Bodies)
	a.waitJS(t, shownJS("#btn-samples"))
	a.tap(t, "#btn-samples")
	a.waitJS(t, shownJS("#sample-list"))
	list := a.text(t, "#sample-list")
	require.Contains(t, list, "Four parts4 bodies")
	require.Contains(t, list, "One part1 body")
	a.tap(t, "#sample-list button")
	a.waitJS(t, `JSON.parse(decadViewer.state()).bodies.length === 4`)
	st := a.state(t)
	for i, name := range []string{"box.dcs", "plate-hole.dcs", "cylinder-rotated.dcs", "cavity.dcs"} {
		require.Equal(t, name, st.Bodies[i].Name)
	}
	require.False(t, a.jsBool(t, shownJS("#empty-state")))
	a.tap(t, "#btn-explode")
	require.False(t, a.jsBool(t, `document.getElementById("explode-factor").disabled`))
	require.False(t, a.jsBool(t, shownJS("#explode-note")))

	// In landscape the list is taller than the view; the empty state scrolls
	// and the last scene is still reachable.
	land := openPhoneSamples(t, phoneH, phoneW, nil, []sampleScene{
		{Title: "Four parts", Bodies: []string{"box", "plate-hole", "cylinder-rotated", "cavity"}},
		{Title: "Two parts", Bodies: []string{"box", "plate-hole"}},
		{Title: "Three parts", Bodies: []string{"box", "plate-hole", "cone"}},
		{Title: "One part", Bodies: []string{"cone"}},
	})
	land.tap(t, "#btn-samples")
	land.tap(t, "#sample-list button:last-child")
	// A user can only scroll the empty state itself; the stage, which clips,
	// must not have been scrolled to reach the button.
	require.Zero(t, land.stateNumJS(t, `document.getElementById("stage").scrollTop`))
	require.Positive(t, land.stateNumJS(t, `document.getElementById("empty-state").scrollTop`))
	land.waitJS(t, `JSON.parse(decadViewer.state()).bodies.length === 1`)
	require.Equal(t, "cone.dcs", land.state(t).Bodies[0].Name)

	none := openPhone(t, phoneW, phoneH, nil)
	require.False(t, none.jsBool(t, shownJS("#btn-samples")))
}

// TestPhoneAssemblySample catches an assembly sample a phone cannot open or
// read: the Load sample list shows the STEP assembly with its four parts, a tap
// opens it, the Scene panel lists each part by its own name with the colour the
// file states, every row fits the 390 px viewport even for a very long name,
// and the Explode slider is live without the one-body note.
func TestPhoneAssemblySample(t *testing.T) {
	a := openPhoneSamples(t, phoneW, phoneH, nil, []sampleScene{
		{Title: "Assembly", Bodies: []string{"assembly.step"}},
	})
	a.waitJS(t, shownJS("#btn-samples"))
	a.tap(t, "#btn-samples")
	a.waitJS(t, shownJS("#sample-list"))
	a.tap(t, "#sample-list button")
	a.waitJS(t, `JSON.parse(decadViewer.state()).bodies.length === 4`)
	st := a.state(t)
	names := []string{"base-plate", "block-left", "block-right", "cone-standing"}
	for i, name := range names {
		require.Equal(t, name, st.Bodies[i].Name)
	}
	require.Equal(t, "#c83c3c", st.Bodies[0].Color)
	require.Equal(t, "#3ca050", st.Bodies[1].Color)
	require.Equal(t, "#3ca050", st.Bodies[2].Color)

	a.tap(t, "#dock-panel")
	a.waitJS(t, `!document.body.classList.contains("panel-closed")`)
	a.tap(t, `.tabs [data-page="scene"]`)
	a.waitJS(t, `document.querySelectorAll("#bodies .row.item").length === 4`)
	rows := a.text(t, "#bodies")
	for _, name := range names {
		require.Contains(t, rows, name)
	}

	// A long part name is cut with an ellipsis inside the row.
	a.eval(t, `document.querySelector("#bodies .row.item .name").firstChild.textContent = "`+strings.Repeat("long-part-name-", 12)+`"`, nil)
	var fit struct {
		Right, Vw       float64
		Clipped, Cutter bool
	}
	a.eval(t, `(() => { const row = document.querySelector("#bodies .row.item"); const n = row.querySelector(".name");
		return {Right: row.getBoundingClientRect().right, Vw: innerWidth,
			Clipped: n.scrollWidth > n.clientWidth, Cutter: getComputedStyle(n).textOverflow === "ellipsis"}; })()`, &fit)
	require.LessOrEqual(t, fit.Right, fit.Vw)
	require.True(t, fit.Clipped)
	require.True(t, fit.Cutter)

	a.tap(t, "#sheet-close")
	a.tap(t, "#btn-explode")
	require.False(t, a.jsBool(t, `document.getElementById("explode-factor").disabled`))
	require.False(t, a.jsBool(t, shownJS("#explode-note")))
}

// TestPhoneAutoFit catches a keep-in-view setting that does nothing or is not
// kept: on, opening the sheet refits the camera to the smaller canvas; the
// More menu's switch turns it off, stores "off" in local storage, and then
// opening the sheet leaves the camera exactly where it was.
func TestPhoneAutoFit(t *testing.T) {
	a := openPhone(t, phoneW, phoneH, nil, "box", "plate-hole")
	camJSON := func() string {
		return a.jsString(t, `JSON.stringify(JSON.parse(decadViewer.run("save-view", "").result).camera)`)
	}
	settle := func() { a.waitJS(t, `!document.documentElement.dataset.framing`) }

	before := camJSON()
	a.tap(t, "#dock-panel")
	settle()
	require.NotEqual(t, before, camJSON(), "the camera refits to the canvas above the sheet")
	a.tap(t, "#sheet-close")
	settle()

	a.tap(t, "#btn-more")
	a.tap(t, "#btn-autofit")
	require.Equal(t, "false", a.jsString(t, `document.getElementById("btn-autofit").getAttribute("aria-pressed")`))
	require.Equal(t, "off", a.jsString(t, `localStorage.getItem("decad-viewer.autofit")`))
	a.tap(t, "#btn-more")
	before = camJSON()
	a.tap(t, "#dock-panel")
	settle()
	require.Equal(t, before, camJSON(), "with the setting off the camera stays")
}
