package e2e_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

// appPage is the shipped page in a headless browser.
type appPage struct {
	viewer
}

// openApp serves the shipped page with the named corpus files as its startup
// bodies, waits until it has loaded them and returns it in a 1280 x 800 window
// with the wide layout in place.
func openApp(t *testing.T, startup ...string) *appPage {
	t.Helper()
	a := openAppWith(t, nil, nil, startup...)
	require.NoError(t, chromedp.Run(a.ctx, chromedp.EmulateViewport(1280, 800)))
	a.waitLayout(t, "wide")
	return a
}

// waitLayout waits until the page has laid itself out for the viewport: the
// page names its layout (wide, compact or rail) in data-layout on <html>, and
// marks a fit it has still to make after a size change in data-framing.
func (a *appPage) waitLayout(t *testing.T, want string) {
	t.Helper()
	require.NoError(t, chromedp.Run(a.ctx, chromedp.Poll(
		fmt.Sprintf(`document.documentElement.dataset.layout === %q && !document.documentElement.dataset.framing`, want), nil,
		chromedp.WithPollingTimeout(10*time.Second))))
}

// sampleScene is a sample the test server lists at /samples.json, in the
// shape decad-viewer-serve serves: a title and corpus bodies.
type sampleScene struct {
	Title  string
	Bodies []string
}

// openAppWith is openApp without the window size: the before actions run
// before the page loads, so a test can load it under device emulation. The
// server also lists samples at /samples.json, an empty list for none.
func openAppWith(t *testing.T, before []chromedp.Action, samples []sampleScene, startup ...string) *appPage {
	t.Helper()
	type entry struct {
		Name string `json:"name"`
		URL  string `json:"url"`
	}
	type sampleEntry struct {
		Title  string  `json:"title"`
		Bodies []entry `json:"bodies"`
	}
	list := []entry{}
	files := map[string][]byte{}
	for i, name := range startup {
		url := fmt.Sprintf("bodies/%d", i)
		list = append(list, entry{Name: name + ".dcs", URL: url})
		files["/"+url] = corpus(t, name)
	}
	sampleList := []sampleEntry{}
	for i, sm := range samples {
		e := sampleEntry{Title: sm.Title, Bodies: []entry{}}
		for j, name := range sm.Bodies {
			url := fmt.Sprintf("samples/%d/%d", i, j)
			// A name with ".step" is a STEP corpus file; any other is a .dcs frame.
			if stem, ok := strings.CutSuffix(name, ".step"); ok {
				e.Bodies = append(e.Bodies, entry{Name: name, URL: url})
				files["/"+url] = corpusFile(t, stem, "step")
				continue
			}
			e.Bodies = append(e.Bodies, entry{Name: name + ".dcs", URL: url})
			files["/"+url] = corpus(t, name)
		}
		sampleList = append(sampleList, e)
	}
	listJSON, err := json.Marshal(list)
	require.NoError(t, err)
	samplesJSON, err := json.Marshal(sampleList)
	require.NoError(t, err)
	ctx := openSiteWith(t, "/app.html", func(mux *http.ServeMux) {
		mux.HandleFunc("/bodies.json", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(listJSON) })
		mux.HandleFunc("/samples.json", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(samplesJSON) })
		for path, data := range files {
			mux.HandleFunc(path, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(data) })
		}
	}, `globalThis.decadViewerStarted === true`, before...)
	return &appPage{viewer{ctx: ctx}}
}

// eval runs a script in the page and decodes its result into out.
func (a *appPage) eval(t *testing.T, script string, out any) {
	t.Helper()
	require.NoError(t, chromedp.Run(a.ctx, chromedp.Evaluate(script, out, awaitPromise)))
}

// pageState is the part of decadViewer.state() the tests read.
type pageState struct {
	Bodies []struct {
		Name    string  `json:"name"`
		Visible bool    `json:"visible"`
		Color   string  `json:"color"`
		Chord   float64 `json:"chordMM"`
		Tris    int     `json:"triangles"`
	} `json:"bodies"`
	Projection string `json:"projection"`
	Display    string `json:"display"`
	PickMode   string `json:"pickMode"`
	Selection  []struct {
		Label string `json:"label"`
	} `json:"selection"`
	Section struct {
		On     bool    `json:"on"`
		Axis   string  `json:"axis"`
		Offset float64 `json:"offset"`
		Flip   bool    `json:"flip"`
	} `json:"section"`
	Measure struct {
		Tool string `json:"tool"`
	} `json:"measure"`
}

func (a *appPage) state(t *testing.T) pageState {
	t.Helper()
	var text string
	a.eval(t, `decadViewer.state()`, &text)
	var st pageState
	require.NoError(t, json.Unmarshal([]byte(text), &st))
	return st
}

// text returns the text content of the first match of a selector.
func (a *appPage) text(t *testing.T, sel string) string {
	t.Helper()
	var s string
	a.eval(t, fmt.Sprintf(`document.querySelector(%q).textContent`, sel), &s)
	return s
}

func (a *appPage) count(t *testing.T, sel string) int {
	t.Helper()
	var n int
	a.eval(t, fmt.Sprintf(`document.querySelectorAll(%q).length`, sel), &n)
	return n
}

func (a *appPage) click(t *testing.T, sel string) {
	t.Helper()
	require.NoError(t, chromedp.Run(a.ctx, chromedp.Click(sel, chromedp.ByQuery)))
}

// canvasCentre returns the centre of the canvas in CSS pixels.
func (a *appPage) canvasCentre(t *testing.T) (float64, float64) {
	t.Helper()
	var r struct{ X, Y float64 }
	a.eval(t, `(() => { const b = document.getElementById("view").getBoundingClientRect();
		return {X: b.left + b.width / 2, Y: b.top + b.height / 2}; })()`, &r)
	return r.X, r.Y
}

// shot takes a screenshot through the page's API.
func (a *appPage) shot(t *testing.T) image.Image { return a.screenshot(t) }

// waitStatus waits until the status line contains want.
func (a *appPage) waitStatus(t *testing.T, want string) {
	t.Helper()
	require.NoError(t, chromedp.Run(a.ctx, chromedp.Poll(
		fmt.Sprintf(`document.getElementById("status").textContent.includes(%q)`, want), nil,
		chromedp.WithPollingTimeout(10*time.Second))))
}

// TestAppStartup catches a page that does not open the bodies the server lists:
// both startup files are loaded, listed in the panel with their names, the status
// line reports the load without an error, and the canvas draws something other
// than the background at its centre.
func TestAppStartup(t *testing.T) {
	a := openApp(t, "box", "plate-hole")
	st := a.state(t)
	require.Len(t, st.Bodies, 2)
	require.Equal(t, "box.dcs", st.Bodies[0].Name)
	require.Equal(t, "plate-hole.dcs", st.Bodies[1].Name)
	require.Equal(t, 2, a.count(t, "#bodies .row"))
	require.Contains(t, a.text(t, "#bodies .row .name"), "box.dcs")
	require.Contains(t, a.text(t, "#status"), "loaded")
	var cls string
	a.eval(t, `document.getElementById("status").className`, &cls)
	require.Empty(t, cls)

	img := a.shot(t)
	cx, cy := img.Bounds().Dx()/2, img.Bounds().Dy()/2
	require.NotEqual(t, clearRGB, pixelOf(img, cx, cy))
	require.Equal(t, clearRGB, pixelOf(img, 4, 4))
}

// TestAppUnverifiedLabels catches missing DCS6 body labels and sender-bound tooltips.
func TestAppUnverifiedLabels(t *testing.T) {
	a := openApp(t)
	var rows []struct {
		Meta  string `json:"meta"`
		Title string `json:"title"`
	}
	a.eval(t, `(() => {
  const body = {format: "DCS6", triangles: 12, senderBoundMM: 0.1, chordMM: 0,
    visible: true, color: "#ffffff"};
  renderBodies([{...body, name: "solid", sheet: false}, {...body, name: "surface", sheet: true}]);
  return Array.from(document.querySelectorAll("#bodies .row"), row => ({
    meta: row.querySelector(".meta").textContent, title: row.querySelector(".name").title
  }));
})()`, &rows)
	require.Len(t, rows, 2)
	require.Contains(t, rows[0].Meta, "display mesh")
	require.Contains(t, rows[0].Meta, "unverified")
	require.Contains(t, rows[0].Title, "sender's boundary bound 0.1 mm")
	require.Contains(t, rows[1].Meta, "sheet")
	require.NotContains(t, rows[1].Meta, "unverified")
	require.Contains(t, rows[1].Title, "sheet")
}

// TestAppEmptyStart catches a page that fails or shows stale text with nothing to
// open: it starts with no bodies and says how to open one.
func TestAppEmptyStart(t *testing.T) {
	a := openApp(t)
	require.Empty(t, a.state(t).Bodies)
	require.Contains(t, a.text(t, "#status"), "open a .dcs or .step file")
	require.Contains(t, a.text(t, "#bodies"), "No bodies")
}

// TestAppToolbar catches toolbar controls that do not reach the viewer: the
// projection button toggles and relabels itself, the display select changes the
// mode, the pick select changes the pick mode, a view button changes the camera
// (the saved view's eye moves to the top), and the section and distance buttons
// show their pressed state.
func TestAppToolbar(t *testing.T) {
	a := openApp(t, "box")
	require.Equal(t, "persp", a.state(t).Projection)
	require.Equal(t, "Perspective", a.text(t, "#btn-projection"))
	a.click(t, "#btn-projection")
	require.Equal(t, "ortho", a.state(t).Projection)
	require.Equal(t, "Orthographic", a.text(t, "#btn-projection"))

	require.NoError(t, chromedp.Run(a.ctx, chromedp.SetValue("#display", "wireframe", chromedp.ByID)))
	require.Equal(t, "wireframe", a.state(t).Display)
	require.NoError(t, chromedp.Run(a.ctx, chromedp.SetValue("#pickmode", "edge", chromedp.ByID)))
	require.Equal(t, "edge", a.state(t).PickMode)

	a.click(t, `button[data-arg="top"]`)
	var cam struct {
		Eye    []float64 `json:"eye"`
		Target []float64 `json:"target"`
	}
	a.eval(t, `JSON.parse(decadViewer.run("save-view", "").result).camera`, &cam)
	// From the top the eye is straight above the target, which is the box centre.
	require.InDelta(t, cam.Target[0], cam.Eye[0], 1e-6*math.Abs(cam.Target[0])+1e-9)
	require.InDelta(t, cam.Target[1], cam.Eye[1], 1e-6*math.Abs(cam.Target[1])+1e-9)
	require.Greater(t, cam.Eye[2], cam.Target[2])

	a.click(t, "#btn-section")
	var pressed string
	a.eval(t, `document.getElementById("btn-section").getAttribute("aria-pressed")`, &pressed)
	require.Equal(t, "true", pressed)
	require.True(t, a.state(t).Section.On)
	a.click(t, "#btn-distance")
	a.eval(t, `document.getElementById("btn-distance").getAttribute("aria-pressed")`, &pressed)
	require.Equal(t, "true", pressed)
	require.Equal(t, "distance", a.state(t).Measure.Tool)
}

// TestAppBodyList catches a panel that does not control bodies: hiding every body
// with its checkbox leaves only the background in the middle of the canvas, showing
// it restores the body, the colour input recolours, "only" isolates, and the
// remove button deletes the row.
func TestAppBodyList(t *testing.T) {
	a := openApp(t, "box", "plate-hole")
	img := a.shot(t)
	mid := [2]int{img.Bounds().Dx() / 2, img.Bounds().Dy() / 2}
	require.NotEqual(t, clearRGB, pixelOf(img, mid[0], mid[1]))

	for i := range 2 {
		a.eval(t, fmt.Sprintf(`(() => { const c = document.querySelectorAll("#bodies .row input[type=checkbox]")[%d];
			c.click(); })()`, i), nil)
	}
	st := a.state(t)
	require.False(t, st.Bodies[0].Visible || st.Bodies[1].Visible)
	require.Equal(t, clearRGB, pixelOf(a.shot(t), mid[0], mid[1]))

	a.click(t, "#btn-show-all")
	require.True(t, a.state(t).Bodies[0].Visible && a.state(t).Bodies[1].Visible)
	require.NotEqual(t, clearRGB, pixelOf(a.shot(t), mid[0], mid[1]))

	a.eval(t, `(() => { const c = document.querySelector("#bodies .row input[type=color]");
		c.value = "#ff0000"; c.dispatchEvent(new Event("input", {bubbles: true})); })()`, nil)
	require.Equal(t, "#ff0000", a.state(t).Bodies[0].Color)

	a.eval(t, `document.querySelectorAll("#bodies .row button")[0].click()`, nil) // "only" on the first
	st = a.state(t)
	require.True(t, st.Bodies[0].Visible)
	require.False(t, st.Bodies[1].Visible)

	a.eval(t, `document.querySelectorAll("#bodies .row button")[3].click()`, nil) // remove the second
	require.Len(t, a.state(t).Bodies, 1)
	require.Equal(t, 1, a.count(t, "#bodies .row"))
}

// TestAppSelection catches a click that the panel does not show: clicking the body
// in the canvas lists it in the selection and fills a readings table with an area,
// the Escape key clears both, and the keyboard is left alone while a text field
// has focus.
func TestAppSelection(t *testing.T) {
	a := openApp(t, "box")
	require.NoError(t, chromedp.Run(a.ctx, chromedp.SetValue("#pickmode", "body", chromedp.ByID)))
	x, y := a.canvasCentre(t)
	require.NoError(t, chromedp.Run(a.ctx, chromedp.MouseClickXY(x, y)))
	require.Equal(t, 1, a.count(t, "#selection .row"))
	require.Contains(t, a.text(t, "#selection"), "box.dcs")
	require.Contains(t, a.text(t, "#readouts"), "volume")
	require.Contains(t, a.text(t, "#readouts"), "1000")

	require.NoError(t, chromedp.Run(a.ctx, chromedp.KeyEvent("\x1b")))
	require.Equal(t, 0, a.count(t, "#selection .row"))
	require.Contains(t, a.text(t, "#readouts"), "Select something")

	// Keys typed into the density field are not viewer shortcuts.
	var before string
	a.eval(t, `decadViewer.run("save-view", "").result`, &before)
	require.NoError(t, chromedp.Run(a.ctx, chromedp.Focus("#density", chromedp.ByID), chromedp.KeyEvent("5")))
	var after string
	a.eval(t, `decadViewer.run("save-view", "").result`, &after)
	require.JSONEq(t, before, after)
}

// TestAppSection catches section controls that do nothing: ticking On, choosing
// axis Z and moving the slider to the middle of the box shows the flat cap colour
// at the centre when looking from the top, and the value label follows.
func TestAppSection(t *testing.T) {
	a := openApp(t, "box")
	a.click(t, `button[data-arg="top"]`)
	require.NoError(t, chromedp.Run(a.ctx, chromedp.SetValue("#section-axis", "z", chromedp.ByID)))
	a.click(t, "#section-on")
	st := a.state(t)
	require.True(t, st.Section.On)
	require.Equal(t, "z", st.Section.Axis)

	a.eval(t, `(() => { const r = document.getElementById("section-offset");
		r.value = "3"; r.dispatchEvent(new Event("input", {bubbles: true})); })()`, nil)
	require.InDelta(t, 3, a.state(t).Section.Offset, 0.05)
	require.Contains(t, a.text(t, "#section-value"), "mm")

	img := a.shot(t)
	near(t, capRGB, pixelOf(img, img.Bounds().Dx()/2, img.Bounds().Dy()/2), "cap at the canvas centre")

	a.click(t, "#section-flip")
	require.True(t, a.state(t).Section.Flip)
}

// TestAppOpenAndDrop catches file input paths that do not load: the Open input
// replaces the scene with a chosen file, the Add input appends a STEP file, and a
// drop of a file with the shift key appends while a plain drop replaces.
func TestAppOpenAndDrop(t *testing.T) {
	a := openApp(t)
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, data, 0o600))
		return p
	}
	boxPath := write("box.dcs", corpus(t, "box"))
	stepPath := write("plate.step", corpusFile(t, "plate-hole", "step"))

	require.NoError(t, chromedp.Run(a.ctx, chromedp.SetUploadFiles("#file-open", []string{boxPath}, chromedp.ByID)))
	a.waitStatus(t, "box.dcs: 1 body loaded")
	require.Len(t, a.state(t).Bodies, 1)

	require.NoError(t, chromedp.Run(a.ctx, chromedp.SetUploadFiles("#file-add", []string{stepPath}, chromedp.ByID)))
	a.waitStatus(t, "plate.step: 1 body loaded")
	st := a.state(t)
	require.Len(t, st.Bodies, 2)
	require.Equal(t, "plate.step", st.Bodies[1].Name)

	drop := func(shift bool, name string, data []byte) {
		a.eval(t, fmt.Sprintf(`(async () => {
			const bytes = Uint8Array.from(atob(%q), (c) => c.charCodeAt(0));
			const dt = new DataTransfer();
			dt.items.add(new File([bytes], %q));
			window.dispatchEvent(new DragEvent("drop", {dataTransfer: dt, shiftKey: %t, bubbles: true, cancelable: true}));
		})()`, base64.StdEncoding.EncodeToString(data), name, shift), nil)
	}
	drop(true, "again.dcs", corpus(t, "cavity"))
	a.waitStatus(t, "again.dcs: 1 body loaded")
	require.Len(t, a.state(t).Bodies, 3)
	drop(false, "only.dcs", corpus(t, "cone"))
	a.waitStatus(t, "only.dcs: 1 body loaded")
	st = a.state(t)
	require.Len(t, st.Bodies, 1)
	require.Equal(t, "only.dcs", st.Bodies[0].Name)

	// A file that is not a body is an error in the status line, and the scene stays.
	drop(false, "junk.dcs", []byte("this is not a body, only text that is long enough"))
	a.waitStatus(t, "junk.dcs:")
	var cls string
	a.eval(t, `document.getElementById("status").className`, &cls)
	require.Equal(t, "error", cls)
	require.Len(t, a.state(t).Bodies, 1)
}

// TestAppDownloads catches exports that never become files: the screenshot button
// hands the browser a PNG blob, the save view button a JSON blob that names the
// view format, and the Load view input restores such a file, which the status line
// confirms.
func TestAppDownloads(t *testing.T) {
	a := openApp(t, "box")
	a.eval(t, `(() => {
		globalThis.blobs = [];
		const make = URL.createObjectURL.bind(URL);
		URL.createObjectURL = (b) => { globalThis.blobs.push(b); return make(b); };
		HTMLAnchorElement.prototype.click = function () { globalThis.names = (globalThis.names || []).concat(this.download); };
	})()`, nil)

	a.click(t, "#btn-screenshot")
	a.click(t, "#btn-save-view")
	var res struct {
		Types []string `json:"types"`
		Names []string `json:"names"`
		Magic string   `json:"magic"`
		Text  string   `json:"text"`
	}
	a.eval(t, `(async () => {
		const [png, json] = globalThis.blobs;
		const head = new Uint8Array(await png.slice(0, 4).arrayBuffer());
		return {types: [png.type, json.type], names: globalThis.names,
			magic: String.fromCharCode(...head.slice(1, 4)), text: await json.text()};
	})()`, &res)
	require.Equal(t, []string{"image/png", "application/json"}, res.Types)
	require.Equal(t, []string{"decad-viewer.png", "decad-view.json"}, res.Names)
	require.Equal(t, "PNG", res.Magic)
	require.Contains(t, res.Text, `"decad-viewer-view"`)

	path := filepath.Join(t.TempDir(), "view.json")
	require.NoError(t, os.WriteFile(path, []byte(res.Text), 0o600))
	a.click(t, `button[data-arg="front"]`)
	require.NoError(t, chromedp.Run(a.ctx, chromedp.SetUploadFiles("#file-view", []string{path}, chromedp.ByID)))
	a.waitStatus(t, "view restored")
	var eye []float64
	a.eval(t, `JSON.parse(decadViewer.run("save-view", "").result).camera.eye`, &eye)
	var want struct {
		Camera struct {
			Eye []float64 `json:"eye"`
		} `json:"camera"`
	}
	require.NoError(t, json.Unmarshal([]byte(res.Text), &want))
	require.Equal(t, want.Camera.Eye, eye)
}

// TestAppChord catches a chord field that never reaches the decoder: a smaller
// chord on the same .dcs file gives more triangles and the body reports that
// chord, a STEP file takes the field's chord too (and decad's 0.01 mm when the
// field is empty), and a chord outside the limits is an error in the status
// line with the scene kept.
func TestAppChord(t *testing.T) {
	a := openApp(t)
	dir := t.TempDir()
	plate := filepath.Join(dir, "plate.dcs")
	require.NoError(t, os.WriteFile(plate, corpus(t, "plate-hole"), 0o600))
	step := filepath.Join(dir, "plate.step")
	require.NoError(t, os.WriteFile(step, corpusFile(t, "plate-hole", "step"), 0o600))

	// open sets the field, uploads file and waits until the first body reports
	// wantChord. The status text alone cannot tell a second identical load from
	// the first.
	open := func(chord, file string, wantChord float64) {
		a.eval(t, fmt.Sprintf(`document.getElementById("chord").value = %q`, chord), nil)
		require.NoError(t, chromedp.Run(a.ctx, chromedp.SetUploadFiles("#file-open", []string{file}, chromedp.ByID)))
		require.NoError(t, chromedp.Run(a.ctx, chromedp.Poll(
			fmt.Sprintf(`(JSON.parse(decadViewer.state()).bodies[0] || {}).chordMM === %v`, wantChord), nil,
			chromedp.WithPollingTimeout(10*time.Second))))
	}
	open("2", plate, 2)
	coarse := a.state(t).Bodies[0]
	open("0.5", plate, 0.5)
	fine := a.state(t).Bodies[0]
	require.Greater(t, fine.Tris, coarse.Tris)

	open("2", step, 2)
	stepCoarse := a.state(t).Bodies[0]
	open("0.5", step, 0.5)
	stepFine := a.state(t).Bodies[0]
	require.Greater(t, stepFine.Tris, stepCoarse.Tris)
	open("", step, 0.01)

	a.eval(t, `document.getElementById("chord").value = "100"`, nil)
	require.NoError(t, chromedp.Run(a.ctx, chromedp.SetUploadFiles("#file-open", []string{plate}, chromedp.ByID)))
	a.waitStatus(t, "plate.dcs: load: limit exceeded")
	var cls string
	a.eval(t, `document.getElementById("status").className`, &cls)
	require.Equal(t, "error", cls)
	require.Equal(t, 0.01, a.state(t).Bodies[0].Chord)
}

// TestAppChrome catches page chrome that does not follow the scene: the empty-state
// card shows only with no bodies, the selection buttons are disabled until something
// is selected, and the panel toggle hides and restores the panel with its
// aria-expanded state.
func TestAppChrome(t *testing.T) {
	visible := func(a *appPage, id string) bool {
		var v bool
		a.eval(t, fmt.Sprintf(`getComputedStyle(document.getElementById(%q)).display !== "none"`, id), &v)
		return v
	}
	disabled := func(a *appPage, id string) bool {
		var v bool
		a.eval(t, fmt.Sprintf(`document.getElementById(%q).disabled`, id), &v)
		return v
	}

	empty := openApp(t)
	require.True(t, visible(empty, "empty-state"))
	require.True(t, disabled(empty, "btn-fit-sel"))

	a := openApp(t, "box")
	require.False(t, visible(a, "empty-state"))
	require.True(t, disabled(a, "btn-fit-sel"))
	require.True(t, disabled(a, "btn-clear-sel"))
	require.NoError(t, chromedp.Run(a.ctx, chromedp.SetValue("#pickmode", "body", chromedp.ByID)))
	x, y := a.canvasCentre(t)
	require.NoError(t, chromedp.Run(a.ctx, chromedp.MouseClickXY(x, y)))
	require.False(t, disabled(a, "btn-fit-sel"))
	require.False(t, disabled(a, "btn-clear-sel"))

	var expanded string
	a.eval(t, `document.getElementById("btn-panel").getAttribute("aria-expanded")`, &expanded)
	require.Equal(t, "true", expanded)
	a.click(t, "#btn-panel")
	a.eval(t, `document.getElementById("btn-panel").getAttribute("aria-expanded")`, &expanded)
	require.Equal(t, "false", expanded)
	var panel string
	a.eval(t, `getComputedStyle(document.getElementById("panel")).visibility`, &panel)
	require.Equal(t, "hidden", panel)
	a.click(t, "#btn-panel")
	a.eval(t, `getComputedStyle(document.getElementById("panel")).visibility`, &panel)
	require.Equal(t, "visible", panel)
}

// TestAppHoverReadout catches a status bar that does not follow the cursor: over
// the box centre the readout holds a world point inside the box bounds
// (0..20, 0..10, 0..5 mm) and the body and face name, and once the cursor
// leaves the canvas it is empty.
func TestAppHoverReadout(t *testing.T) {
	a := openApp(t, "box")
	require.Equal(t, "", a.text(t, "#hover"))
	x, y := a.canvasCentre(t)
	// The browser sends no move for an unchanged position, and an earlier test
	// may have left the mouse at the centre.
	a.mouse(t, input.MouseMoved, x-30, y, nil)
	a.mouse(t, input.MouseMoved, x, y, nil)
	require.NoError(t, chromedp.Run(a.ctx, chromedp.Poll(
		`document.getElementById("hover").textContent !== ""`, nil, chromedp.WithPollingTimeout(10*time.Second))))
	text := a.text(t, "#hover")
	m := regexp.MustCompile(`^x (-?[0-9.]+)  y (-?[0-9.]+)  z (-?[0-9.]+) mm  \|  box\.dcs: face [0-9]+ \(plane\)$`).FindStringSubmatch(text)
	require.NotNil(t, m, text)
	bounds := [3]float64{20, 10, 5}
	for i, hi := range bounds {
		v, err := strconv.ParseFloat(m[i+1], 64)
		require.NoError(t, err)
		require.GreaterOrEqual(t, v, -0.001)
		require.LessOrEqual(t, v, hi+0.001)
	}

	a.mouse(t, input.MouseMoved, 4, 4, nil)
	require.NoError(t, chromedp.Run(a.ctx, chromedp.Poll(
		`document.getElementById("hover").textContent === ""`, nil, chromedp.WithPollingTimeout(10*time.Second))))
}

// TestAppHelpOverlay catches a shortcut list that cannot be opened or closed:
// the ? key and the toolbar button open it, Escape closes it without clearing
// the selection (a second Escape does), and ? typed into a text field does not
// open it.
func TestAppHelpOverlay(t *testing.T) {
	a := openApp(t, "box")
	hidden := func() bool {
		var h bool
		a.eval(t, `document.getElementById("help").hidden`, &h)
		return h
	}
	require.True(t, hidden())
	require.NoError(t, chromedp.Run(a.ctx, chromedp.SetValue("#pickmode", "body", chromedp.ByID)))
	x, y := a.canvasCentre(t)
	require.NoError(t, chromedp.Run(a.ctx, chromedp.MouseClickXY(x, y)))
	require.Equal(t, 1, a.count(t, "#selection .row"))

	require.NoError(t, chromedp.Run(a.ctx, chromedp.KeyEvent("?")))
	require.False(t, hidden())
	require.Contains(t, a.text(t, "#help"), "Fit the selection")
	require.NoError(t, chromedp.Run(a.ctx, chromedp.KeyEvent("\x1b")))
	require.True(t, hidden())
	require.Equal(t, 1, a.count(t, "#selection .row"))
	require.NoError(t, chromedp.Run(a.ctx, chromedp.KeyEvent("\x1b")))
	require.Equal(t, 0, a.count(t, "#selection .row"))

	a.click(t, "#btn-help")
	require.False(t, hidden())
	a.click(t, "#help-close")
	require.True(t, hidden())

	require.NoError(t, chromedp.Run(a.ctx, chromedp.Focus("#density", chromedp.ByID), chromedp.KeyEvent("?")))
	require.True(t, hidden())
}

// TestAppUndoRedo catches history that never reaches the page: a display change
// enables Undo, the button and Ctrl-Z both revert it, Ctrl-Shift-Z and the Redo
// button reapply it, and a camera move is not a step.
func TestAppUndoRedo(t *testing.T) {
	a := openApp(t, "box")
	disabled := func(sel string) bool {
		var d bool
		a.eval(t, fmt.Sprintf(`document.querySelector(%q).disabled`, sel), &d)
		return d
	}
	require.True(t, disabled("#btn-undo"))
	require.True(t, disabled("#btn-redo"))

	require.NoError(t, chromedp.Run(a.ctx, chromedp.SetValue("#display", "wireframe", chromedp.ByID)))
	a.eval(t, `document.getElementById("display").dispatchEvent(new Event("change", {bubbles: true}))`, nil)
	require.Equal(t, "wireframe", a.state(t).Display)
	require.False(t, disabled("#btn-undo"))

	a.click(t, "#btn-undo")
	require.Equal(t, "shaded-edges", a.state(t).Display)
	require.True(t, disabled("#btn-undo"))
	require.False(t, disabled("#btn-redo"))
	a.click(t, "#btn-redo")
	require.Equal(t, "wireframe", a.state(t).Display)

	require.NoError(t, chromedp.Run(a.ctx, chromedp.Focus("#view", chromedp.ByID)))
	require.NoError(t, chromedp.Run(a.ctx, chromedp.KeyEvent("z", chromedp.KeyModifiers(input.ModifierCtrl))))
	require.Equal(t, "shaded-edges", a.state(t).Display)
	require.NoError(t, chromedp.Run(a.ctx, chromedp.KeyEvent("Z", chromedp.KeyModifiers(input.ModifierCtrl|input.ModifierShift))))
	require.Equal(t, "wireframe", a.state(t).Display)

	// A view command moves the camera and leaves the stacks as they are.
	a.click(t, `button[data-arg="top"]`)
	require.False(t, disabled("#btn-undo"))
	require.True(t, disabled("#btn-redo"))
}

// TestAppDensity catches a density field that does not reach the readings or is
// forgotten: 7.85 g/cm³ typed in the field gives the box a mass of 7.85 g
// with decad's bound, the value is kept in local storage, and after a reload the
// field and the program hold 7.85 again; a refused value (0) is not kept.
func TestAppDensity(t *testing.T) {
	a := openApp(t, "box")
	require.Equal(t, "1", a.jsStringApp(t, `document.getElementById("density").value`))
	require.NoError(t, chromedp.Run(a.ctx, chromedp.SetValue("#pickmode", "body", chromedp.ByID)))
	x, y := a.canvasCentre(t)
	require.NoError(t, chromedp.Run(a.ctx, chromedp.MouseClickXY(x, y)))
	require.Contains(t, a.text(t, "#readouts"), "mass")

	require.NoError(t, chromedp.Run(a.ctx, chromedp.SetValue("#density", "7.85", chromedp.ByID)))
	a.waitJS(t, `JSON.parse(decadViewer.state()).measure.density === 7.85`)
	var mass float64
	a.eval(t, `JSON.parse(decadViewer.state()).readouts[0].rows.find((r) => r.name === "mass").value`, &mass)
	require.InDelta(t, 7.85, mass, 1e-9)
	require.Equal(t, "7.85", a.jsStringApp(t, `localStorage.getItem("decad-viewer.density")`))

	require.NoError(t, chromedp.Run(a.ctx, chromedp.SetValue("#density", "0", chromedp.ByID)))
	require.Equal(t, "7.85", a.jsStringApp(t, `localStorage.getItem("decad-viewer.density")`))

	require.NoError(t, chromedp.Run(a.ctx, chromedp.Reload()))
	a.waitJS(t, `globalThis.decadViewerStarted === true`)
	require.Equal(t, 7.85, a.stateNumApp(t, `JSON.parse(decadViewer.state()).measure.density`))
	a.waitJS(t, `document.getElementById("density").value === "7.85"`)
}

func (a *appPage) jsStringApp(t *testing.T, expr string) string {
	t.Helper()
	var s string
	a.eval(t, expr, &s)
	return s
}

func (a *appPage) stateNumApp(t *testing.T, expr string) float64 {
	t.Helper()
	var v float64
	a.eval(t, expr, &v)
	return v
}
