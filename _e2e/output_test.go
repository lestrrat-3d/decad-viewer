package e2e_test

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"testing"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

// screenshot takes a PNG from the page and decodes it.
func (v *viewer) screenshot(t *testing.T) image.Image {
	t.Helper()
	var res struct {
		Error string `json:"error"`
		B64   string `json:"b64"`
		W     int    `json:"w"`
		H     int    `json:"h"`
	}
	require.NoError(t, chromedp.Run(v.ctx, chromedp.Evaluate(`(() => {
		const r = decadViewer.screenshot();
		if (r.error) return {error: r.error};
		let s = "";
		r.png.forEach((b) => { s += String.fromCharCode(b); });
		return {error: "", b64: btoa(s), w: r.width, h: r.height};
	})()`, &res)))
	require.Empty(t, res.Error)
	data, err := base64.StdEncoding.DecodeString(res.B64)
	require.NoError(t, err)
	img, err := png.Decode(bytes.NewReader(data))
	require.NoError(t, err)
	require.Equal(t, res.W, img.Bounds().Dx())
	require.Equal(t, res.H, img.Bounds().Dy())
	return img
}

func pixelOf(img image.Image, x, y int) [3]byte {
	r, g, b, _ := img.At(x, y).RGBA()
	return [3]byte{byte(r >> 8), byte(g >> 8), byte(b >> 8)}
}

// TestViewerScreenshot catches a screenshot that is empty, flipped, mis-sized or
// not what is on screen: at device scale 2 the PNG is 512 px square, its centre is
// the front face colour of the box, its corner the clear colour, the frame is the
// same as the framebuffer read-back, and a box offset to the +X side shows on the
// right half only, so a mirror would fail.
func TestViewerScreenshot(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "box"))
	require.NoError(t, chromedp.Run(v.ctx, chromedp.EmulateViewport(frameSize, frameSize, chromedp.EmulateScale(2))))
	v.draw(t, frontView([3]float64{0, 5, 0})) // the box fills the top right
	img := v.screenshot(t)
	require.Equal(t, 2*frameSize, img.Bounds().Dx())
	require.Equal(t, 2*frameSize, img.Bounds().Dy())

	face := lambert(solid, [3]float64{0, 0, 1})
	// The front face spans x 0..20 mm and z 0..5 mm: CSS columns 128..288, rows 88..128.
	near(t, face, pixelOf(img, 2*168, 2*108), "top-right of the picture is the face")
	require.Equal(t, clearRGB, pixelOf(img, 2*88, 2*168), "bottom left is the background")
	require.Equal(t, clearRGB, pixelOf(img, 2*88, 2*108), "top left is the background")

	read := v.render(t)
	for _, p := range [][2]int{{2 * 168, 2 * 108}, {2 * 168, 2 * 130}, {10, 10}, {2 * 140, 2 * 100}} {
		require.Equal(t, read.at(p[0], p[1]), pixelOf(img, p[0], p[1]), "pixel %v", p)
	}
	v.requireNoPanics(t)
}

// TestViewerSaveRestoreView catches a view that does not survive a save and a
// restore through the page: after orbiting, cutting and recolouring, the saved
// text restored into a freshly loaded page gives the same camera and the same
// frame, pixel for pixel.
func TestViewerSaveRestoreView(t *testing.T) {
	a := openViewer(t)
	_, _ = a.load(t, corpus(t, "box"))
	a.draw(t, ortho([3]float64{60, -50, 40}, boxCentre))
	require.Empty(t, a.run(t, "section-axis", "z"))
	require.Empty(t, a.run(t, "section", "on"))
	require.Empty(t, a.run(t, "section-offset", "3.5"))
	require.Empty(t, a.run(t, "body-color", "0 #12ab34"))
	require.Empty(t, a.run(t, "display", "shaded"))
	want := a.render(t)
	camera := a.getView(t)

	var saved struct {
		Result string `json:"result"`
		Error  string `json:"error"`
	}
	require.NoError(t, chromedp.Run(a.ctx, chromedp.Evaluate(`(() => {
		const r = decadViewer.run("save-view", "");
		return {result: r.result || "", error: r.error || ""};
	})()`, &saved)))
	require.Empty(t, saved.Error)
	require.Contains(t, saved.Result, "decad-viewer-view")

	b := openViewer(t)
	_, _ = b.load(t, corpus(t, "box"))
	var restored struct {
		Error string `json:"error"`
	}
	require.NoError(t, chromedp.Run(b.ctx, chromedp.Evaluate(
		`(() => { const r = decadViewer.run("restore-view", `+quote(saved.Result)+`); return {error: r.error || ""}; })()`,
		&restored)))
	require.Empty(t, restored.Error)
	require.Equal(t, camera, b.getView(t))
	require.Equal(t, want.RGBA, b.render(t).RGBA)

	require.NoError(t, chromedp.Run(b.ctx, chromedp.Evaluate(
		`(() => { const r = decadViewer.run("restore-view", "{}"); return {error: r.error || ""}; })()`, &restored)))
	require.Contains(t, restored.Error, "bad saved view")
	require.Equal(t, want.RGBA, b.render(t).RGBA, "a refused restore changes nothing")
	a.requireNoPanics(t)
	b.requireNoPanics(t)
}

func quote(s string) string {
	var buf bytes.Buffer
	buf.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"', '\\':
			buf.WriteByte('\\')
			buf.WriteRune(r)
		case '\n':
			buf.WriteString(`\n`)
		case '\r':
			buf.WriteString(`\r`)
		case '\t':
			buf.WriteString(`\t`)
		default:
			buf.WriteRune(r)
		}
	}
	buf.WriteByte('"')
	return buf.String()
}
