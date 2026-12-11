package serve_test

import (
	"io"
	"net/http"
	"testing"
	"testing/fstest"

	"github.com/lestrrat-3d/decad-viewer/internal/remote"
	"github.com/lestrrat-3d/decad-viewer/internal/serve"
	"github.com/stretchr/testify/require"
)

const indexPath = "index.html"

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
		indexPath:           {Data: []byte("<html>page</html>"), Mode: 0o644, ModTime: fstestEpoch, Sys: nil},
		"decad-viewer.wasm": {Data: []byte("wasm-bytes"), Mode: 0o644, ModTime: fstestEpoch, Sys: nil},
	}
	s, err := serve.New("127.0.0.1:0", site, []serve.Body{{Name: "a.dcs", Data: []byte("DCS1-body")}, {Name: "b.step", Data: []byte("STEP-body")}}, nil)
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

// TestNoBody catches a body route that answers when no body was given, and
// body and sample lists that are not empty arrays.
func TestNoBody(t *testing.T) {
	site := fstest.MapFS{indexPath: {Data: []byte("x"), Mode: 0o644, ModTime: fstestEpoch, Sys: nil}}
	s, err := serve.New("127.0.0.1:0", site, nil, nil)
	require.NoError(t, err)
	ctx, cancel := contextWithCancel(t)
	ctrl, err := s.Run(ctx)
	require.NoError(t, err)
	code, _ := get(t, "http://"+ctrl.Addr().String()+"/bodies/0")
	require.Equal(t, http.StatusNotFound, code)
	code, body := get(t, "http://"+ctrl.Addr().String()+"/bodies.json")
	require.Equal(t, http.StatusOK, code)
	require.JSONEq(t, `[]`, body)
	code, body = get(t, "http://"+ctrl.Addr().String()+"/samples.json")
	require.Equal(t, http.StatusOK, code)
	require.JSONEq(t, `[]`, body)
	cancel()
	require.ErrorIs(t, ctrl.Wait(), serve.ErrServerClosed)
}

// TestNeedsIndex catches a site without a page being accepted.
func TestNeedsIndex(t *testing.T) {
	_, err := serve.New("127.0.0.1:0", fstest.MapFS{}, nil, nil)
	require.Error(t, err)
}

func TestStartupBodiesRequireLoopback(t *testing.T) {
	site := fstest.MapFS{indexPath: {Data: []byte("viewer"), Mode: 0o644, ModTime: fstestEpoch, Sys: nil}}
	s, err := serve.New("0.0.0.0:0", site, []serve.Body{{Name: "private.dcs", Data: []byte("body")}}, nil,
		serve.WithRemote("test-token"))
	require.NoError(t, err)
	_, err = s.Run(t.Context())
	require.ErrorContains(t, err, "startup body files require a loopback listener")
}

// TestBindError catches a bind failure reported through the controller
// instead of Run: a malformed address fails Run itself.
func TestBindError(t *testing.T) {
	site := fstest.MapFS{indexPath: {Data: []byte("x"), Mode: 0o644, ModTime: fstestEpoch, Sys: nil}}
	s, err := serve.New("not an address", site, nil, nil)
	require.NoError(t, err)
	ctrl, err := s.Run(t.Context())
	require.Error(t, err)
	require.Nil(t, ctrl)
}

// TestSamples catches sample scenes served from the wrong path or listed out of
// order: body j of sample i is at /samples/i/j with its bytes, /samples.json
// lists the titles and relative URLs in order, a body past the end is absent,
// and a caller changing its slice after New changes nothing served.
func TestSamples(t *testing.T) {
	site := fstest.MapFS{indexPath: {Data: []byte("x"), Mode: 0o644, ModTime: fstestEpoch, Sys: nil}}
	samples := []serve.Sample{
		{Title: "Two parts", Bodies: []serve.Body{{Name: "a.dcs", Data: []byte("A")}, {Name: "b.dcs", Data: []byte("B")}}},
		{Title: "One part", Bodies: []serve.Body{{Name: "c.dcs", Data: []byte("C")}}},
	}
	s, err := serve.New("127.0.0.1:0", site, nil, samples)
	require.NoError(t, err)
	samples[0].Bodies[0].Data = []byte("changed")
	samples[1].Title = "changed"

	ctx, cancel := contextWithCancel(t)
	ctrl, err := s.Run(ctx)
	require.NoError(t, err)
	base := "http://" + ctrl.Addr().String()
	code, body := get(t, base+"/samples.json")
	require.Equal(t, http.StatusOK, code)
	require.JSONEq(t, `[{"title":"Two parts","bodies":[{"name":"a.dcs","url":"samples/0/0"},{"name":"b.dcs","url":"samples/0/1"}]},
		{"title":"One part","bodies":[{"name":"c.dcs","url":"samples/1/0"}]}]`, body)
	for path, want := range map[string]string{"/samples/0/0": "A", "/samples/0/1": "B", "/samples/1/0": "C"} {
		code, body = get(t, base+path)
		require.Equal(t, http.StatusOK, code, path)
		require.Equal(t, want, body, path)
	}
	code, _ = get(t, base+"/samples/1/1")
	require.Equal(t, http.StatusNotFound, code)
	cancel()
	require.ErrorIs(t, ctrl.Wait(), serve.ErrServerClosed)
}

// TestRemoteConfigTailscale catches the page asked for a token that Tailscale
// sign-in replaces, or told it needs none when the request is not signed in.
func TestRemoteConfigTailscale(t *testing.T) {
	site := fstest.MapFS{indexPath: {Data: []byte("x"), Mode: 0o644, ModTime: fstestEpoch, Sys: nil}}
	s, err := serve.New("127.0.0.1:0", site, nil, nil, serve.WithRemote("test-token"),
		serve.WithTailscale(remote.Tailscale{Users: []string{"alice@example.com"}, Hosts: []string{"box.example.ts.net"}}))
	require.NoError(t, err)
	ctx, cancel := contextWithCancel(t)
	ctrl, err := s.Run(ctx)
	require.NoError(t, err)
	for login, want := range map[string]string{
		"alice@example.com": `{"enabled":true,"tokenRequired":false}`,
		"bob@example.com":   `{"enabled":true,"tokenRequired":true}`,
		"":                  `{"enabled":true,"tokenRequired":true}`,
	} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+ctrl.Addr().String()+"/remote-config.json", nil)
		require.NoError(t, err)
		req.Host = "box.example.ts.net"
		req.Header.Set("Tailscale-User-Login", login)
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		data, err := io.ReadAll(resp.Body)
		require.NoError(t, resp.Body.Close())
		require.NoError(t, err)
		require.JSONEq(t, want, string(data), login)
	}
	cancel()
	require.ErrorIs(t, ctrl.Wait(), serve.ErrServerClosed)
}
