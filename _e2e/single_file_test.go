package e2e_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/chromedp/cdproto/network"
	cdpPage "github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

func TestSingleFileOffline(t *testing.T) {
	page := filepath.Join(t.TempDir(), "viewer.html")
	cmd := exec.CommandContext(t.Context(), "go", "run", "-C", "..", "./cmd/decad-viewer-build", "-o", page)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", out)
	block := chromedp.ActionFunc(func(ctx context.Context) error {
		_, err := cdpPage.AddScriptToEvaluateOnNewDocument(`window.fetchCount = 0; window.fetch = () => { window.fetchCount++; throw new Error('network disabled'); };`).Do(ctx)
		if err != nil {
			return err
		}
		if err := network.Enable().Do(ctx); err != nil {
			return err
		}
		return network.EmulateNetworkConditions(true, 0, 0, 0).Do(ctx)
	})
	ctx := openURL(t, "file://"+filepath.ToSlash(page), `globalThis.decadViewerStarted === true`, block)
	var references int
	require.NoError(t, chromedp.Run(ctx, chromedp.Evaluate(`document.querySelectorAll('[src], link[href], a[href]:not([href^="#"])').length`, &references)))
	require.Zero(t, references)
	step, err := filepath.Abs("../internal/fixture/testdata/corpus/current/box.step")
	require.NoError(t, err)
	require.NoError(t, chromedp.Run(ctx, chromedp.SetUploadFiles("#file-open", []string{step}, chromedp.ByQuery)))
	require.NoError(t, chromedp.Run(ctx, chromedp.Poll(`JSON.parse(decadViewer.state()).bodies.length === 1`, nil, chromedp.WithPollingTimeout(20*time.Second))))
	b := base64.StdEncoding.EncodeToString(corpus(t, "cone"))
	script := fmt.Sprintf(`(() => { const dt = new DataTransfer(); const b = Uint8Array.from(atob(%q), c => c.charCodeAt(0)); dt.items.add(new File([b], 'cone.dcs')); window.dispatchEvent(new DragEvent('drop', {dataTransfer:dt,bubbles:true,cancelable:true})); })()`, b)
	require.NoError(t, chromedp.Run(ctx, chromedp.Evaluate(script, nil)))
	require.NoError(t, chromedp.Run(ctx, chromedp.Poll(`(JSON.parse(decadViewer.state()).bodies[0] || {}).name === 'cone.dcs'`, nil, chromedp.WithPollingTimeout(20*time.Second))))
	var fetches int
	require.NoError(t, chromedp.Run(ctx, chromedp.Evaluate(`fetchCount`, &fetches)))
	require.Zero(t, fetches)
}
