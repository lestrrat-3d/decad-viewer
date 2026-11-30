package serve_test

import (
	"io"
	"net/http"
	"testing"
	"testing/fstest"

	"github.com/lestrrat-3d/decad-viewer/internal/serve"
	"github.com/stretchr/testify/require"
)

func get(t testing.TB, url string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	require.NoError(t, err)
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(data)
}

// TestRoutes catches a page, program or body served from the wrong path: the
// site files are served at their paths and the body at /body.dcs.
func TestRoutes(t *testing.T) {
	site := fstest.MapFS{
		"index.html":        {Data: []byte("<html>page</html>"), Mode: 0o644, ModTime: fstestEpoch, Sys: nil},
		"decad-viewer.wasm": {Data: []byte("wasm-bytes"), Mode: 0o644, ModTime: fstestEpoch, Sys: nil},
	}
	s, err := serve.New("127.0.0.1:0", site, []byte("DCS1-body"))
	require.NoError(t, err)

	ctx, cancel := contextWithCancel(t)
	ctrl, err := s.Run(ctx)
	require.NoError(t, err)
	base := "http://" + ctrl.Addr().String()

	code, body := get(t, base+"/")
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "<html>page</html>", body)
	code, body = get(t, base+"/decad-viewer.wasm")
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "wasm-bytes", body)
	code, body = get(t, base+"/body.dcs")
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "DCS1-body", body)
	code, _ = get(t, base+"/missing")
	require.Equal(t, http.StatusNotFound, code)

	require.NoError(t, ctrl.Err(), "no error while running")
	cancel()
	require.ErrorIs(t, ctrl.Wait(), serve.ErrServerClosed)
}

// TestNoBody catches a /body.dcs route that answers when no body was given.
func TestNoBody(t *testing.T) {
	site := fstest.MapFS{"index.html": {Data: []byte("x"), Mode: 0o644, ModTime: fstestEpoch, Sys: nil}}
	s, err := serve.New("127.0.0.1:0", site, nil)
	require.NoError(t, err)
	ctx, cancel := contextWithCancel(t)
	ctrl, err := s.Run(ctx)
	require.NoError(t, err)
	code, _ := get(t, "http://"+ctrl.Addr().String()+"/body.dcs")
	require.Equal(t, http.StatusNotFound, code)
	cancel()
	require.ErrorIs(t, ctrl.Wait(), serve.ErrServerClosed)
}

// TestNeedsIndex catches a site without a page being accepted.
func TestNeedsIndex(t *testing.T) {
	_, err := serve.New("127.0.0.1:0", fstest.MapFS{}, nil)
	require.Error(t, err)
}

// TestBindError catches a bind failure reported through the controller
// instead of Run: a malformed address fails Run itself.
func TestBindError(t *testing.T) {
	site := fstest.MapFS{"index.html": {Data: []byte("x"), Mode: 0o644, ModTime: fstestEpoch, Sys: nil}}
	s, err := serve.New("not an address", site, nil)
	require.NoError(t, err)
	ctrl, err := s.Run(t.Context())
	require.Error(t, err)
	require.Nil(t, ctrl)
}
