package e2e_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

type remoteState struct {
	Online     bool   `json:"online"`
	Generation string `json:"generation"`
	State      struct {
		BodyCount int `json:"bodyCount"`
		Camera    struct {
			Eye [3]float64 `json:"eye"`
		} `json:"camera"`
		Bodies []struct {
			Name string `json:"name"`
		} `json:"bodies"`
	} `json:"state"`
}

// TestRemoteViewer catches lost authentication and leases across reloads and
// server restarts, and verifies the CLI can still control the authenticated tab.
func TestRemoteViewer(t *testing.T) {
	const token = "e2e-viewer-token"
	dir := t.TempDir()
	root, err := filepath.Abs("..")
	require.NoError(t, err)
	build := exec.CommandContext(t.Context(), "go", "build", "-o", dir+string(os.PathSeparator),
		"./cmd/decad-viewer-serve", "./cmd/decad-viewer-ctl")
	build.Dir = root
	output, err := build.CombinedOutput()
	require.NoError(t, err, "%s", output)

	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	for _, name := range []string{"decad-viewer-ctl", "decad-viewer-serve"} {
		help := exec.CommandContext(t.Context(), filepath.Join(dir, name+suffix), "-help")
		help.Env = append(os.Environ(), "DECAD_VIEWER_TOKEN=dummy-not-for-help")
		output, err := help.CombinedOutput()
		require.NoError(t, err)
		require.NotContains(t, string(output), "dummy-not-for-help")
	}
	start := func(addr, credential string) (string, func()) {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		server := exec.CommandContext(ctx, filepath.Join(dir, "decad-viewer-serve"+suffix), "-remote-token", credential,
			"-addr", addr, "-remote", "-samples", "")
		server.Dir = root
		server.Stderr = os.Stderr
		pipe, err := server.StdoutPipe()
		require.NoError(t, err)
		require.NoError(t, server.Start())
		stop := sync.OnceFunc(func() { cancel(); _ = server.Wait() })
		t.Cleanup(stop)
		scan := bufio.NewScanner(pipe)
		require.True(t, scan.Scan(), "server did not report a listen address: %v", scan.Err())
		address, ok := strings.CutPrefix(scan.Text(), "serving ")
		require.True(t, ok, "unexpected server startup message %q", scan.Text())
		return address, stop
	}
	address, stop := start("127.0.0.1:0", "")
	owner := openURL(t, address, "globalThis.decadViewerStarted === true")
	submit := func(value string) {
		t.Helper()
		require.NoError(t, chromedp.Run(owner,
			chromedp.WaitVisible("#remote-password"),
			chromedp.SendKeys("#remote-password", value),
			chromedp.Click("#remote-form button[type=submit]", chromedp.ByQuery)))
	}
	invoke := func(args ...string) ([]byte, error) {
		command := exec.CommandContext(t.Context(), filepath.Join(dir, "decad-viewer-ctl"+suffix),
			append([]string{"-url", address, "-token", token}, args...)...)
		return command.CombinedOutput()
	}
	ctl := func(args ...string) []byte {
		t.Helper()
		output, err := invoke(args...)
		require.NoError(t, err, "%s", output)
		return output
	}
	state := func() remoteState {
		t.Helper()
		var state remoteState
		require.NoError(t, json.Unmarshal(ctl("state"), &state))
		return state
	}
	require.Eventually(t, func() bool { return state().Online }, 5*time.Second, 100*time.Millisecond)
	target, err := url.Parse(address)
	require.NoError(t, err)
	stop()
	_, stop = start(target.Host, token)
	require.NoError(t, chromedp.Run(owner,
		chromedp.WaitVisible("#remote-password"),
		chromedp.Click("#remote-close", chromedp.ByID),
		chromedp.WaitNotVisible("#remote-dialog"),
		chromedp.Evaluate(`document.querySelector("#remote-access").click()`, nil)))
	submit("wrong-token")
	require.NoError(t, chromedp.Run(owner, chromedp.Poll(
		`localStorage.getItem("decad-viewer.remote-token") === null && !document.querySelector("#remote-password").value`, nil)))
	// Hold the successful registration response after the server has granted
	// the lease. The dialog must stay open until the browser saves the token.
	require.NoError(t, chromedp.Run(owner, chromedp.Evaluate(`{
		const fetchRemote = window.fetch;
		window.fetch = async (path, options) => {
			const response = await fetchRemote(path, options);
			if (path === "api/v1/tab" && options?.method === "POST" && response.ok) {
				await new Promise(resolve => { window.finishRegistration = resolve; });
			}
			return response;
		};
	}`, nil)))
	submit(token)
	require.NoError(t, chromedp.Run(owner, chromedp.Poll(`typeof window.finishRegistration === "function"`, nil)))
	var waiting bool
	require.NoError(t, chromedp.Run(owner, chromedp.Evaluate(
		`document.querySelector("#remote-dialog").open && localStorage.getItem("decad-viewer.remote-token") === null`, &waiting)))
	require.True(t, waiting, "the dialog should stay open until the token is saved")
	require.NoError(t, chromedp.Run(owner,
		chromedp.Evaluate(`window.finishRegistration()`, nil),
		chromedp.Poll(fmt.Sprintf(`localStorage.getItem("decad-viewer.remote-token") === %q &&
		  !document.querySelector("#remote-dialog").open`, token), nil)))
	generation := state().Generation
	require.NoError(t, chromedp.Run(owner, chromedp.Reload()))
	require.Eventually(t, func() bool { s := state(); return s.Online && s.Generation != generation },
		10*time.Second, 100*time.Millisecond)
	require.NoError(t, chromedp.Run(owner, chromedp.Poll(
		fmt.Sprintf(`document.querySelector("#remote-password").value === %q &&
		  !document.querySelector("#remote-dialog").open && !location.href.includes(%q)`, token, token), nil)))
	body := os.Getenv("DECAD_VIEWER_E2E_BODY")
	if body == "" {
		body = filepath.Join(root, "internal", "fixture", "testdata", "corpus", "current", "box.dcs")
	}
	ctl("load", body)
	afterLoad := state()
	count := 1
	if expected := os.Getenv("DECAD_VIEWER_E2E_BODY_COUNT"); expected != "" {
		count, err = strconv.Atoi(expected)
		require.NoError(t, err)
	}
	require.Len(t, afterLoad.State.Bodies, count)
	require.Equal(t, filepath.Base(body), strings.Split(afterLoad.State.Bodies[0].Name, " #")[0])

	ctl("camera.preset", `{"name":"front"}`)
	front := state().State.Camera.Eye
	capture := func() []byte {
		t.Helper()
		var data []byte
		require.Eventually(t, func() bool {
			var err error
			data, err = invoke("screenshot.capture")
			return err == nil
		}, 5*time.Second, 200*time.Millisecond)
		return data
	}
	a, err := png.Decode(bytes.NewReader(capture()))
	require.NoError(t, err)
	ctl("camera.orbit", `{"azimuth":0.5,"elevation":0.3}`)
	require.NotEqual(t, front, state().State.Camera.Eye)
	b, err := png.Decode(bytes.NewReader(capture()))
	require.NoError(t, err)
	bounds := a.Bounds()
	require.Equal(t, bounds, b.Bounds())
	probes := 0
	for y := bounds.Dy() / 3; y < bounds.Dy()*2/3; y += 5 {
		for x := bounds.Dx() / 3; x < bounds.Dx()*2/3; x += 5 {
			if a.At(x, y) != b.At(x, y) {
				probes++
			}
		}
	}
	require.Greater(t, probes, 20, "orbit did not change the rendered model region")

	generation = state().Generation
	key := fmt.Sprintf("%s.%012x%020x", generation, time.Now().UnixMilli(), 1)

	// The corpus supplies real bodywire frames. Repeating them isolates the
	// body-count limit from the triangle and upload limits.
	box := corpus(t, "box")
	batch := func(count int) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "boxes.dcs")
		require.NoError(t, os.WriteFile(path, bytes.Repeat(box, count), 0o600))
		return path
	}
	upload := func(args ...string) ([]byte, error) {
		t.Helper()
		var output []byte
		var uploadErr error
		require.Eventually(t, func() bool {
			output, uploadErr = invoke(args...)
			return !strings.Contains(string(output), "429 Too Many Requests")
		}, 10*time.Second, 200*time.Millisecond)
		return output, uploadErr
	}
	loadBatch := func(args ...string) {
		t.Helper()
		output, err := upload(args...)
		require.NoError(t, err, "%s", output)
	}
	loadBatch("load", batch(78))
	require.Equal(t, 78, state().State.BodyCount)
	loadBatch("load", "--append", batch(50))
	require.Equal(t, 128, state().State.BodyCount)
	var names []string
	require.NoError(t, chromedp.Run(owner, chromedp.Evaluate(
		`JSON.parse(decadViewer.state()).bodies.map(body => body.name)`, &names)))
	require.Equal(t, 128, len(names))
	require.Equal(t, "boxes.dcs #1", names[0])
	require.Equal(t, "boxes.dcs #1 #2", names[78])
	seen := make(map[string]struct{}, len(names))
	for _, name := range names {
		seen[name] = struct{}{}
	}
	require.Equal(t, 128, len(seen), "appended body names must be unique")
	output, err = upload("load", "--append", batch(1))
	require.Error(t, err, "%s", output)
	require.Contains(t, string(output), "body limit")
	require.Equal(t, 128, state().State.BodyCount)

	loadBatch("load", batch(1))
	ctl("camera.preset", `{"name":"front"}`)
	var armed bool
	require.NoError(t, chromedp.Run(owner, chromedp.Evaluate(`(() => {
		const gl = document.querySelector("#view").getContext("webgl2");
		const loss = gl.getExtension("WEBGL_lose_context");
		if (!loss) return false;
		const bufferData = gl.bufferData;
		gl.bufferData = function(...args) {
			gl.bufferData = bufferData;
			const result = bufferData.apply(gl, args);
			loss.loseContext();
			return result;
		};
		return true;
	})()`, &armed)))
	require.True(t, armed)
	beforeAppend := state().State.Camera.Eye
	// WebGL reports CONTEXT_LOST_WEBGL only once. The second CLI call
	// uses a fresh request ID against the same still-lost context.
	for attempt, message := range []string{"webgl: error 0x9242 while drawing", "webgl: context lost"} {
		output, err = upload("load", "--append", batch(1))
		require.Error(t, err, "append attempt %d should fail", attempt+1)
		require.Contains(t, string(output), message)
		var live remoteState
		require.NoError(t, chromedp.Run(owner, chromedp.Evaluate(
			`({state: JSON.parse(decadViewer.remoteState())})`, &live)))
		require.Equal(t, 1, live.State.BodyCount, "a rejected append must leave the live scene unchanged")
		require.Equal(t, beforeAppend, live.State.Camera.Eye)
	}

	ctl("-id", key, "scene.clear")
	require.Empty(t, state().State.Bodies)
	standby, closeStandby := chromedp.NewContext(owner)
	t.Cleanup(closeStandby)
	require.NoError(t, chromedp.Run(standby, chromedp.Navigate(address), chromedp.Poll("globalThis.decadViewerStarted === true", nil)))
	require.Equal(t, generation, state().Generation)
	require.NoError(t, chromedp.Run(owner, chromedp.Navigate("about:blank")))
	require.Eventually(t, func() bool { s := state(); return s.Online && s.Generation != generation },
		10*time.Second, 200*time.Millisecond)
	output, err = invoke("-id", key, "scene.clear")
	require.Error(t, err)
	require.Contains(t, string(output), "generation is stale")

	generation = state().Generation
	key = fmt.Sprintf("%s.%012x%020x", generation, time.Now().UnixMilli(), 1)
	ctl("-id", key, "scene.clear")
	require.NoError(t, chromedp.Run(standby, chromedp.Evaluate(`globalThis.remoteRestartProbe = true`, nil)))
	stop()
	start(target.Host, token)
	require.Eventually(t, func() bool { s := state(); return s.Online && s.Generation != generation },
		10*time.Second, 200*time.Millisecond)
	require.NoError(t, chromedp.Run(standby, chromedp.Poll(`globalThis.remoteRestartProbe === true`, nil)))
	output, err = invoke("-id", key, "scene.clear")
	require.Error(t, err)
	require.Contains(t, string(output), "generation is stale")
	generation = state().Generation
	require.NoError(t, chromedp.Run(standby, chromedp.Evaluate(`
		dispatchEvent(new PageTransitionEvent("pagehide", {persisted: true}));
		dispatchEvent(new PageTransitionEvent("pageshow", {persisted: true}));
	`, nil)))
	require.Eventually(t, func() bool { s := state(); return s.Online && s.Generation != generation },
		10*time.Second, 200*time.Millisecond)
	ctl("camera.fit")
	require.NoError(t, chromedp.Run(standby,
		chromedp.Evaluate(`document.querySelector("#remote-access").click()`, nil),
		chromedp.Click("#remote-forget", chromedp.ByID),
		chromedp.Poll(`localStorage.getItem("decad-viewer.remote-token") === null &&
		  !document.querySelector("#remote-password").value`, nil)))
	require.Eventually(t, func() bool { return !state().Online }, 5*time.Second, 100*time.Millisecond)
	require.NoError(t, chromedp.Run(standby, chromedp.Reload(),
		chromedp.WaitVisible("#remote-password")))
	require.False(t, state().Online)
}
