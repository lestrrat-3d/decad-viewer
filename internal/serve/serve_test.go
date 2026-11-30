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
// site files are served at their paths, the bodies at /bodies/<i> in order, and
// the list at /bodies.json names them with relative URLs.
func TestRoutes(t *testing.T) {
	site := fstest.MapFS{
		"index.html":        {Data: []byte("<html>page</html>"), Mode: 0o644, ModTime: fstestEpoch, Sys: nil},
		"decad-viewer.wasm": {Data: []byte("wasm-bytes"), Mode: 0o644, ModTime: fstestEpoch, Sys: nil},
	}
	s, err := serve.New("127.0.0.1:0", site, []serve.Body{{Name: "a.dcs", Data: []byte("DCS1-body")}, {Name: "b.step", Data: []byte("STEP-body")}})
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
	code, body = get(t, base+"/bodies/0")
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "DCS1-body", body)
	code, body = get(t, base+"/bodies/1")
	require.Equal(t, http.StatusOK, code)
	require.Equal(t, "STEP-body", body)
	code, body = get(t, base+"/bodies.json")
	require.Equal(t, http.StatusOK, code)
	require.JSONEq(t, `[{"name":"a.dcs","url":"bodies/0"},{"name":"b.step","url":"bodies/1"}]`, body)
	code, _ = get(t, base+"/bodies/2")
	require.Equal(t, http.StatusNotFound, code)
	code, _ = get(t, base+"/missing")
	require.Equal(t, http.StatusNotFound, code)

	require.NoError(t, ctrl.Err(), "no error while running")
	cancel()
	require.ErrorIs(t, ctrl.Wait(), serve.ErrServerClosed)
}

// TestNoBody catches a body route that answers when no body was given, and a
// list that is not an empty array.
func TestNoBody(t *testing.T) {
	site := fstest.MapFS{"index.html": {Data: []byte("x"), Mode: 0o644, ModTime: fstestEpoch, Sys: nil}}
	s, err := serve.New("127.0.0.1:0", site, nil)
	require.NoError(t, err)
	ctx, cancel := contextWithCancel(t)
	ctrl, err := s.Run(ctx)
	require.NoError(t, err)
	code, _ := get(t, "http://"+ctrl.Addr().String()+"/bodies/0")
	require.Equal(t, http.StatusNotFound, code)
	code, body := get(t, "http://"+ctrl.Addr().String()+"/bodies.json")
	require.Equal(t, http.StatusOK, code)
	require.JSONEq(t, `[]`, body)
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
