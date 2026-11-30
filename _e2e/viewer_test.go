package e2e_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

// viewerHTML hosts the viewer program in a 256 x 256 CSS pixel canvas.
const viewerHTML = `<!doctype html>
<html><body style="margin:0">
<canvas id="view" style="width:256px;height:256px;display:block;touch-action:none"></canvas>
<script src="wasm_exec.js"></script>
<script>
const go = new Go();
WebAssembly.instantiateStreaming(fetch("viewer.wasm"), go.importObject)
  .then((r) => { go.run(r.instance); })
  .catch((e) => { globalThis.decadViewerSmokeError = String(e); });
</script>
</body></html>
`

// buildViewer compiles the shipped program with the e2e tag, which registers
// globalThis.decadViewerTest, into dir. It builds in the parent module.
func buildViewer(ctx context.Context, dir string) error {
	root, err := filepath.Abs("..")
	if err != nil {
		return err
	}
	build := exec.CommandContext(ctx, "go", "build", "-C", root, "-tags", "e2e",
		"-o", filepath.Join(dir, "viewer.wasm"), "./cmd/decad-viewer")
	build.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	if out, err := build.CombinedOutput(); err != nil {
		return &buildError{err: err, output: string(out)}
	}
	return nil
}

const (
	frameSize = 256
	// ambient and diffuse are the shading model's factors (documented in
	// agent-docs/design.md): colour = base * (ambient + diffuse * max(n.L, 0)).
	ambient = 0.25
	diffuse = 0.75
	// pxPerMM is the scale of the test views: half height 16 mm over 128 px.
	pxPerMM = 8.0
)

// Material colours of the viewer, as 8-bit-exact fractions (agent-docs/design.md).
var (
	solid    = [3]float64{0.625, 0.75, 0.875}
	sheetBck = [3]float64{0.875, 0.5, 0.25}
	edge     = [3]byte{32, 32, 32}
	clearRGB = [3]byte{16, 32, 64}
)

// light is the unit direction toward the light in view space: (1, 1, 2) / sqrt(6).
var light = [3]float64{1 / math.Sqrt(6), 1 / math.Sqrt(6), 2 / math.Sqrt(6)}

// lambert returns base * (ambient + diffuse * max(n . light, 0)) in 8-bit, for
// a unit view-space normal.
func lambert(base [3]float64, n [3]float64) [3]byte {
	d := math.Max(n[0]*light[0]+n[1]*light[1]+n[2]*light[2], 0)
	var out [3]byte
	for i := range out {
		out[i] = byte(math.Round(255 * base[i] * (ambient + diffuse*d)))
	}
	return out
}

// frame is one read-back framebuffer, rows top-down.
type frame struct {
	Width  int   `json:"w"`
	Height int   `json:"h"`
	RGBA   []int `json:"rgba"`
}

func (f frame) at(x, y int) [3]byte {
	i := (y*f.Width + x) * 4
	return [3]byte{byte(f.RGBA[i]), byte(f.RGBA[i+1]), byte(f.RGBA[i+2])}
}

// near fails unless got is within 2 per channel of want: one for rounding
// between Go and the GPU and one for float32 shader arithmetic.
func near(t *testing.T, want, got [3]byte, msg string, args ...any) {
	t.Helper()
	for i := range want {
		require.InDelta(t, float64(want[i]), float64(got[i]), 2, "channel %d: %s", i, fmt.Sprintf(msg, args...))
	}
}

// viewer is a page with the viewer program running.
type viewer struct {
	// ctx is the chromedp context of one browser tab; every method runs in it.
	ctx context.Context //nolint:containedctx // a test helper bound to one tab
}

func openViewer(t *testing.T) *viewer {
	t.Helper()
	return &viewer{ctx: openSitePage(t, "/viewer.html")}
}

// corpus returns the bytes of a committed corpus frame.
func corpus(t *testing.T, name string) []byte { return corpusFile(t, name, "dcs") }

// corpusFile returns the bytes of a committed corpus file, "dcs" or "step".
func corpusFile(t *testing.T, name, ext string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "internal", "fixture", "testdata", "corpus", "current", name+"."+ext))
	require.NoError(t, err)
	return data
}

// load sends bytes to the viewer and returns the rejection text, or "" when
// the load resolved, and the body count.
func (v *viewer) load(t *testing.T, data []byte) (string, int) {
	t.Helper()
	var res struct {
		Error  string `json:"error"`
		Bodies int    `json:"bodies"`
	}
	script := fmt.Sprintf(`(async () => {
		const b64 = %q;
		const bytes = Uint8Array.from(atob(b64), (c) => c.charCodeAt(0));
		try {
			const r = await decadViewerTest.load(bytes);
			return {error: "", bodies: r.bodies};
		} catch (e) {
			return {error: String(e), bodies: 0};
		}
	})()`, base64.StdEncoding.EncodeToString(data))
	require.NoError(t, chromedp.Run(v.ctx, chromedp.Evaluate(script, &res, awaitPromise)))
	return res.Error, res.Bodies
}

func awaitPromise(p *runtime.EvaluateParams) *runtime.EvaluateParams { return p.WithAwaitPromise(true) }

// view is the argument of setView.
type view struct {
	Projection   string     `json:"projection"`
	Eye          [3]float64 `json:"eye"`
	Target       [3]float64 `json:"target"`
	Up           [3]float64 `json:"up"`
	HalfHeightMM float64    `json:"halfHeightMM"`
	FovYDeg      float64    `json:"fovYDeg"`
}

// ortho returns an orthographic view with the test scale.
func ortho(eye, target [3]float64) view {
	return view{
		Projection: "ortho", Eye: eye, Target: target, Up: [3]float64{0, 0, 1},
		HalfHeightMM: frameSize / 2 / pxPerMM, FovYDeg: 45,
	}
}

// draw sets the view, renders one frame and returns it.
func (v *viewer) draw(t *testing.T, vw view) frame {
	t.Helper()
	text, err := json.Marshal(vw)
	require.NoError(t, err)
	var failed string
	require.NoError(t, chromedp.Run(v.ctx, chromedp.Evaluate(fmt.Sprintf(`decadViewerTest.setView(%q)`, text), &failed)))
	require.Empty(t, failed)
	require.NoError(t, chromedp.Run(v.ctx, chromedp.Evaluate(`decadViewerTest.render()`, &failed)))
	require.Empty(t, failed)
	return v.pixels(t)
}

func (v *viewer) pixels(t *testing.T) frame {
	t.Helper()
	var f frame
	require.NoError(t, chromedp.Run(v.ctx, chromedp.Evaluate(`(() => {
		const p = decadViewerTest.pixels();
		return {w: p.width, h: p.height, rgba: Array.from(p.rgba)};
	})()`, &f)))
	require.Len(t, f.RGBA, f.Width*f.Height*4)
	return f
}

func (v *viewer) panics(t *testing.T) int {
	t.Helper()
	var n int
	require.NoError(t, chromedp.Run(v.ctx, chromedp.Evaluate(`decadViewerTest.panics()`, &n)))
	return n
}

// requireNoPanics is the end-of-test check every L5 test makes.
func (v *viewer) requireNoPanics(t *testing.T) {
	t.Helper()
	require.Zero(t, v.panics(t), "the viewer recovered a panic")
}

// boxCentre is the centre of the fixture box (20 x 10 x 5 mm).
var boxCentre = [3]float64{10, 5, 2.5}

// frontView looks along +Y at the box from the front, centred on target.
func frontView(target [3]float64) view {
	return ortho([3]float64{target[0], target[1] - 50, target[2]}, target)
}

// TestViewerRendererIsSwiftShader catches the job silently running a different
// renderer than the software GPU the probes were designed for.
func TestViewerRendererIsSwiftShader(t *testing.T) {
	v := openViewer(t)
	var info string
	require.NoError(t, chromedp.Run(v.ctx, chromedp.Evaluate(`decadViewerTest.rendererInfo()`, &info)))
	require.Contains(t, info, "SwiftShader")
	v.requireNoPanics(t)
}

// TestViewerBackground catches a viewport or clear misconfigured: a probe
// outside the projected box is exactly the clear colour, and the frame is the
// canvas's size.
func TestViewerBackground(t *testing.T) {
	v := openViewer(t)
	errText, bodies := v.load(t, corpus(t, "box"))
	require.Empty(t, errText)
	require.Equal(t, 1, bodies)

	f := v.draw(t, frontView(boxCentre))
	require.Equal(t, frameSize, f.Width)
	require.Equal(t, frameSize, f.Height)
	require.Equal(t, clearRGB, f.at(8, 8))
	require.Equal(t, clearRGB, f.at(frameSize-8, frameSize-8))
	v.requireNoPanics(t)
}

// TestViewerAsymmetricPlacement catches transposed or mirrored matrices and a
// readPixels Y flip: looking at the origin, the box (+X and +Z of it) fills the
// top-right and leaves the bottom-left empty.
func TestViewerAsymmetricPlacement(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "box"))
	f := v.draw(t, frontView([3]float64{0, 5, 0}))

	// The front face spans x 0..20 mm and z 0..5 mm: columns 128..288 and rows
	// 88..128. Probes sit well inside it and well outside it.
	front := lambert(solid, [3]float64{0, 0, 1})
	near(t, front, f.at(168, 108), "top-right probe")
	require.Equal(t, clearRGB, f.at(88, 168), "bottom-left probe")
	require.Equal(t, clearRGB, f.at(88, 108), "top-left probe")
	require.Equal(t, clearRGB, f.at(168, 168), "bottom-right probe")
	v.requireNoPanics(t)
}

// TestViewerFaceShading catches normals that are not uploaded or shader
// errors: looking at the box from the front-right, the front face (normal -Y)
// and the right face (normal +X) show the Lambert colour of their analytic
// view-space normals, and the two differ.
func TestViewerFaceShading(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "box"))

	a := 1 / math.Sqrt2
	f := v.draw(t, ortho([3]float64{boxCentre[0] + 50, boxCentre[1] - 50, boxCentre[2]}, boxCentre))

	// Camera basis for forward (-a, a, 0) with +Z up: right (a, a, 0), up
	// (0, 0, 1). View-space normal = (n.right, n.up, n.back) with back = -forward.
	frontFace := lambert(solid, [3]float64{-a, 0, a})
	rightFace := lambert(solid, [3]float64{a, 0, a})
	require.NotEqual(t, frontFace, rightFace)

	// Probe at each face centre, projected analytically: the offset from the
	// target along right and up, in pixels.
	probe := func(p [3]float64) (int, int) {
		d := [3]float64{p[0] - boxCentre[0], p[1] - boxCentre[1], p[2] - boxCentre[2]}
		x := (d[0]*a + d[1]*a) * pxPerMM
		y := d[2] * pxPerMM
		return frameSize/2 + int(math.Round(x)), frameSize/2 - int(math.Round(y))
	}
	x, y := probe([3]float64{10, 0, 2.5})
	near(t, frontFace, f.at(x, y), "front face at (%d,%d)", x, y)
	x, y = probe([3]float64{20, 5, 2.5})
	near(t, rightFace, f.at(x, y), "right face at (%d,%d)", x, y)
	v.requireNoPanics(t)
}

// TestViewerSheetBackSide catches culling on sheets: seen from either side, the
// open sheet's wall is drawn, one side in the front colour and the other in the
// back colour, each shaded with its flipped or unflipped normal.
func TestViewerSheetBackSide(t *testing.T) {
	v := openViewer(t)
	errText, _ := v.load(t, corpus(t, "sheet-open"))
	require.Empty(t, errText)

	// The wall y=0 spans x 0..20, z 0..5. From -Y or +Y its normal in view
	// space is +Z or -Z; shading uses the facing normal either way.
	wall := [3]float64{10, 0, 2.5}
	facing := [3]float64{0, 0, 1}
	front, back := lambert(solid, facing), lambert(sheetBck, facing)

	fromFront := v.draw(t, ortho([3]float64{10, -50, 2.5}, wall)).at(frameSize/2, frameSize/2)
	fromBack := v.draw(t, ortho([3]float64{10, 50, 2.5}, wall)).at(frameSize/2, frameSize/2)
	require.NotEqual(t, clearRGB, fromFront, "wall culled seen from -Y")
	require.NotEqual(t, clearRGB, fromBack, "wall culled seen from +Y")

	isFront := func(c [3]byte) bool { return near2(front, c) }
	isBack := func(c [3]byte) bool { return near2(back, c) }
	require.True(t, (isFront(fromFront) && isBack(fromBack)) || (isBack(fromFront) && isFront(fromBack)),
		"want one side %v and the other %v, got %v and %v", front, back, fromFront, fromBack)
	v.requireNoPanics(t)
}

func near2(want, got [3]byte) bool {
	for i := range want {
		if math.Abs(float64(want[i])-float64(got[i])) > 2 {
			return false
		}
	}
	return true
}

// TestViewerEdgeOverlay catches an edge pass that is missing or hidden: the
// box's bottom front edge (z=0, y=0) projects to row 148 of the front view,
// and some pixel of the 3 x 3 window around it is the edge colour.
func TestViewerEdgeOverlay(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "box"))
	f := v.draw(t, frontView(boxCentre))

	row := frameSize/2 + int(2.5*pxPerMM)
	found := false
	for dy := -1; dy <= 1; dy++ {
		for dx := -1; dx <= 1; dx++ {
			if near2(edge, f.at(frameSize/2+dx, row+dy)) {
				found = true
			}
		}
	}
	require.True(t, found, "no edge-coloured pixel near (%d,%d)", frameSize/2, row)
	v.requireNoPanics(t)
}

// TestViewerLoadFailure catches L1 errors lost in the bridge, and a failed load
// clearing the scene: corrupt bytes reject with L1's error text, the previous
// scene still renders identically, and no panic was recovered.
func TestViewerLoadFailure(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "box"))
	before := v.draw(t, frontView(boxCentre))

	errText, bodies := v.load(t, []byte("this is not a body frame at all, just text"))
	require.Contains(t, errText, "load: malformed input")
	require.Zero(t, bodies)

	after := v.pixels(t)
	require.Equal(t, before.RGBA, after.RGBA, "the scene changed after a failed load")
	var failed string
	require.NoError(t, chromedp.Run(v.ctx, chromedp.Evaluate(`decadViewerTest.render()`, &failed)))
	require.Empty(t, failed)
	require.Equal(t, before.RGBA, v.pixels(t).RGBA, "the scene changed after a render following a failed load")
	v.requireNoPanics(t)
}

// TestViewerGuardRecoversPanic catches a panic that ends the page or goes
// unseen: a callback that panics rejects its promise with the panic text, the
// counter reads 1, and the page keeps rendering.
func TestViewerGuardRecoversPanic(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "box"))
	before := v.draw(t, frontView(boxCentre))

	var rejected string
	require.NoError(t, chromedp.Run(v.ctx, chromedp.Evaluate(`(async () => {
		try { await decadViewerTest.crash(); return ""; } catch (e) { return String(e); }
	})()`, &rejected, awaitPromise)))
	require.Contains(t, rejected, "panic: injected test panic")
	require.Equal(t, 1, v.panics(t))

	require.Equal(t, before.RGBA, v.draw(t, frontView(boxCentre)).RGBA)
}

// TestViewerHiDPI catches CSS-pixel against framebuffer-pixel mistakes: with a
// device pixel ratio of 2 the framebuffer is 512 px square and the same
// geometry lands on the doubled pixel positions.
func TestViewerHiDPI(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "box"))
	require.NoError(t, chromedp.Run(v.ctx, chromedp.EmulateViewport(frameSize, frameSize, chromedp.EmulateScale(2))))

	vw := frontView(boxCentre)
	vw.HalfHeightMM = frameSize / 2 / pxPerMM // 256 CSS px cover 32 mm
	f := v.draw(t, vw)
	require.Equal(t, 2*frameSize, f.Width)
	require.Equal(t, 2*frameSize, f.Height)

	// Front face centre is the frame centre; the clear corner is outside.
	near(t, lambert(solid, [3]float64{0, 0, 1}), f.at(frameSize, frameSize), "face centre")
	require.Equal(t, clearRGB, f.at(16, 16))
	v.requireNoPanics(t)
}

// TestViewerSTEPLoad catches a STEP file refused or misplaced by the browser
// path: the box loads from STEP, its front face shows the Lambert colour of
// its normal, and the area beside it is background.
func TestViewerSTEPLoad(t *testing.T) {
	v := openViewer(t)
	errText, bodies := v.load(t, corpusFile(t, "box", "step"))
	require.Empty(t, errText)
	require.Equal(t, 1, bodies)

	f := v.draw(t, frontView([3]float64{0, 5, 0}))
	near(t, lambert(solid, [3]float64{0, 0, 1}), f.at(168, 108), "front face")
	require.Equal(t, clearRGB, f.at(88, 168))
	v.requireNoPanics(t)
}

// buildApp compiles the shipped program, without the test hook, into dir as
// decad-viewer.wasm and copies the shipped page as app.html.
func buildApp(ctx context.Context, dir string) error {
	root, err := filepath.Abs("..")
	if err != nil {
		return err
	}
	build := exec.CommandContext(ctx, "go", "build", "-C", root, "-o", filepath.Join(dir, "decad-viewer.wasm"), "./cmd/decad-viewer")
	build.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	if out, err := build.CombinedOutput(); err != nil {
		return &buildError{err: err, output: string(out)}
	}
	page, err := os.ReadFile(filepath.Join(root, "web", "index.html"))
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "app.html"), page, 0o644)
}
