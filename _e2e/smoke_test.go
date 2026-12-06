package e2e_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

const (
	smokeSize = 64

	indexHTML = `<!doctype html>
<html><body>
<script src="wasm_exec.js"></script>
<script>
const go = new Go();
WebAssembly.instantiateStreaming(fetch("smoke.wasm"), go.importObject)
  .then((r) => { go.run(r.instance); })
  .catch((e) => { globalThis.decadViewerSmokeError = String(e); });
</script>
</body></html>
`
)

var (
	clearColour    = [4]byte{16, 32, 64, 255}
	triangleColour = [4]byte{200, 40, 40, 255}
)

// siteDir holds the built smoke program, wasm_exec.js and index.html.
var siteDir string

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	dir, err := os.MkdirTemp("", "decad-viewer-e2e-*")
	if err != nil {
		os.Stderr.WriteString("create temp dir: " + err.Error() + "\n")
		return 1
	}
	defer os.RemoveAll(dir)

	if err := buildSite(context.Background(), dir); err != nil {
		os.Stderr.WriteString("build site: " + err.Error() + "\n")
		return 1
	}
	siteDir = dir
	return m.Run()
}

// buildSite compiles the smoke program to WASM and writes the files the page
// needs into dir.
func buildSite(ctx context.Context, dir string) error {
	build := exec.CommandContext(ctx, "go", "build", "-o", filepath.Join(dir, "smoke.wasm"), "./smoke")
	build.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	if out, err := build.CombinedOutput(); err != nil {
		return &buildError{err: err, output: string(out)}
	}

	goroot, err := exec.CommandContext(ctx, "go", "env", "GOROOT").Output()
	if err != nil {
		return err
	}
	execJS, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(goroot)), "lib", "wasm", "wasm_exec.js"))
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "wasm_exec.js"), execJS, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(indexHTML), 0o644); err != nil {
		return err
	}
	if err := buildViewer(ctx, dir); err != nil {
		return err
	}
	if err := buildApp(ctx, dir); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "viewer.html"), []byte(viewerHTML), 0o644)
}

type buildError struct {
	err    error
	output string
}

func (e *buildError) Error() string { return e.err.Error() + ": " + e.output }

// openPage serves the smoke site, starts headless Chrome on SwiftShader and
// loads the page. It returns a context to run chromedp actions in.
func openPage(t *testing.T) context.Context {
	t.Helper()
	return openSitePage(t, "/index.html")
}

// openSitePage is openPage for any page of the site.
func openSitePage(t *testing.T, page string) context.Context {
	t.Helper()
	return openSiteWith(t, page, nil, `globalThis.decadViewerTest !== undefined || globalThis.decadViewerSmokeError !== undefined`)
}

// openSiteWith serves the site, lets setup add routes to the mux, starts headless
// Chrome, runs the before actions (device emulation, scripts) and loads page,
// which is ready when the ready expression is true.
func openSiteWith(t *testing.T, page string, setup func(*http.ServeMux), ready string, before ...chromedp.Action) context.Context {
	t.Helper()

	mux := http.NewServeMux()
	if setup != nil {
		setup(mux)
	}
	mux.Handle("/", http.FileServer(http.Dir(siteDir)))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return openURL(t, srv.URL+page, ready, before...)
}

func openURL(t *testing.T, url, ready string, before ...chromedp.Action) context.Context {
	t.Helper()

	opts := append(chromedp.DefaultExecAllocatorOptions[:],
		chromedp.Flag("headless", true),
		chromedp.Flag("use-angle", "swiftshader"),
		chromedp.Flag("enable-unsafe-swiftshader", true),
	)
	if bin := os.Getenv("CHROME_BIN"); bin != "" {
		opts = append(opts, chromedp.ExecPath(bin))
	}
	// The page is served by this test and loads nothing else, so the sandbox
	// adds no protection; user-namespace limits on runners and containers
	// would otherwise stop Chrome from starting.
	opts = append(opts, chromedp.NoSandbox)

	allocCtx, cancelAlloc := chromedp.NewExecAllocator(t.Context(), opts...)
	t.Cleanup(cancelAlloc)
	ctx, cancelCtx := chromedp.NewContext(allocCtx)
	t.Cleanup(cancelCtx)
	ctx, cancelTimeout := context.WithTimeout(ctx, 60*time.Second)
	t.Cleanup(cancelTimeout)

	require.NoError(t, chromedp.Run(ctx, before...))
	require.NoError(t, chromedp.Run(ctx,
		chromedp.Navigate(url),
		chromedp.Poll(ready, nil, chromedp.WithPollingTimeout(30*time.Second)),
	))

	var smokeErr string
	require.NoError(t, chromedp.Run(ctx, chromedp.Evaluate(`globalThis.decadViewerSmokeError || ""`, &smokeErr)))
	require.Empty(t, smokeErr, "smoke program failed to start")
	return ctx
}

// TestSmokeRendererIsSwiftShader catches the job silently running a different
// renderer than the software GPU the probes were designed for.
func TestSmokeRendererIsSwiftShader(t *testing.T) {
	ctx := openPage(t)

	var info string
	require.NoError(t, chromedp.Run(ctx, chromedp.Evaluate(`decadViewerTest.rendererInfo()`, &info)))
	require.Contains(t, info, "SwiftShader")
}

// TestSmokeProbes catches a WebGL draw that does not reach the framebuffer or
// is read back mirrored: the top-right probe must be the triangle colour and
// the bottom-left probe the clear colour, both exact.
func TestSmokeProbes(t *testing.T) {
	ctx := openPage(t)

	var frame struct {
		Width  int   `json:"w"`
		Height int   `json:"h"`
		RGBA   []int `json:"rgba"`
	}
	require.NoError(t, chromedp.Run(ctx, chromedp.Evaluate(`(() => {
		decadViewerTest.render();
		const p = decadViewerTest.pixels();
		return {w: p.width, h: p.height, rgba: Array.from(p.rgba)};
	})()`, &frame)))
	require.Equal(t, smokeSize, frame.Width)
	require.Equal(t, smokeSize, frame.Height)
	require.Len(t, frame.RGBA, smokeSize*smokeSize*4)

	at := func(x, y int) [4]byte {
		i := (y*frame.Width + x) * 4
		return [4]byte{byte(frame.RGBA[i]), byte(frame.RGBA[i+1]), byte(frame.RGBA[i+2]), byte(frame.RGBA[i+3])}
	}

	// Rows are top-down. The probes sit well inside their regions.
	require.Equal(t, triangleColour, at(3*smokeSize/4, smokeSize/4), "top-right probe")
	require.Equal(t, clearColour, at(smokeSize/4, 3*smokeSize/4), "bottom-left probe")
}
