package e2e_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type remoteState struct {
	Online bool `json:"online"`
	State  struct {
		Camera struct {
			Eye [3]float64 `json:"eye"`
		} `json:"camera"`
		Bodies []struct {
			Name string `json:"name"`
		} `json:"bodies"`
	} `json:"state"`
}

func TestRemoteViewer(t *testing.T) {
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
	ctx, cancel := context.WithCancel(t.Context())
	server := exec.CommandContext(ctx, filepath.Join(dir, "decad-viewer-serve"+suffix), "-remote-token", "",
		"-addr", "127.0.0.1:0", "-remote", "-samples", "")
	server.Dir = root
	server.Stderr = os.Stderr
	pipe, err := server.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, server.Start())
	t.Cleanup(func() {
		cancel()
		_ = server.Wait()
	})
	scan := bufio.NewScanner(pipe)
	require.True(t, scan.Scan(), "server did not report a listen address: %v", scan.Err())
	address, ok := strings.CutPrefix(scan.Text(), "serving ")
	require.True(t, ok, "unexpected server startup message %q", scan.Text())
	openURL(t, address, "globalThis.decadViewerStarted === true")

	ctl := func(args ...string) []byte {
		t.Helper()
		command := exec.CommandContext(t.Context(), filepath.Join(dir, "decad-viewer-ctl"+suffix),
			append([]string{"-url", address, "-token", ""}, args...)...)
		output, err := command.CombinedOutput()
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
	a := ctl("screenshot.capture")
	ctl("camera.orbit", `{"azimuth":0.5,"elevation":0.3}`)
	require.NotEqual(t, front, state().State.Camera.Eye)
	b := ctl("screenshot.capture")
	cfg, err := png.DecodeConfig(bytes.NewReader(b))
	require.NoError(t, err)
	require.Positive(t, cfg.Width)
	require.Positive(t, cfg.Height)
	require.False(t, bytes.Equal(a, b), "orbit did not change the captured frame")
	ctl("camera.set", `{"projection":"perspective","eye":[80,-120,90],"target":[0,0,0],"up":[0,0,1],"fovY":0.8}`)
	require.Equal(t, [3]float64{80, -120, 90}, state().State.Camera.Eye)
	ctl("scene.clear")
	require.Empty(t, state().State.Bodies)
}
