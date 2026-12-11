package remote_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lestrrat-3d/decad-viewer/internal/remote"
	"github.com/stretchr/testify/require"
)

const (
	token      = "test-token"
	authHeader = "Authorization"
)

func TestTokenFlagPrecedence(t *testing.T) {
	t.Setenv("DECAD_VIEWER_TOKEN", token)
	for _, tc := range []struct {
		flags []string
		want  string
	}{
		{nil, token}, {[]string{"-token=explicit"}, "explicit"}, {[]string{"-token="}, ""},
	} {
		flags := flag.NewFlagSet("test", flag.ContinueOnError)
		flags.String("token", "", "")
		require.NoError(t, flags.Parse(tc.flags))
		require.Equal(t, tc.want, remote.Token(flags, "token"))
	}
}

func TestParseCommand(t *testing.T) {
	for _, tc := range []struct {
		name, op, args string
		ok             bool
	}{
		{"clear", "scene.clear", `{}`, true},
		{"null args", "scene.clear", `null`, false},
		{"unexpected field", "scene.clear", `{"file":"foo.dcs"}`, false},
		{"unknown op", "unknown", `{}`, false},
		{"preset", "camera.preset", `{"name":"iso"}`, true},
		{"orbit", "camera.orbit", `{"azimuth":0.5,"elevation":0}`, true},
		{"orbit limit", "camera.orbit", `{"azimuth":99,"elevation":0}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(remote.Command{Op: tc.op, Args: json.RawMessage(tc.args)})
			require.NoError(t, err)
			_, err = remote.Parse(bytes.NewReader(data))
			if tc.ok {
				require.NoError(t, err)
				_, err = remote.Parse(bytes.NewReader(append(data, []byte(`{}`)...)))
				require.Error(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
}

func request(t *testing.T, handler http.Handler, method, path string, body io.Reader, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, "http://127.0.0.1"+remote.Prefix+path, body)
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	out := httptest.NewRecorder()
	handler.ServeHTTP(out, req)
	return out
}

func TestRemoteAuthAndLimits(t *testing.T) {
	for _, tc := range []struct {
		name, method, path, auth, origin string
		body                             io.Reader
		want                             int
	}{
		{"no token", "GET", "state", "", "", nil, http.StatusUnauthorized},
		{"wrong token", "GET", "state", "Bearer wrong", "", nil, http.StatusUnauthorized},
		{"wrong origin", "GET", "state", "Bearer " + token, "http://other.test", nil, http.StatusForbidden},
		{"right origin", "GET", "state", "Bearer " + token, "http://127.0.0.1", nil, http.StatusOK},
		{"oversize command", "POST", "command", "Bearer " + token, "", testReader(remote.MaxCommandBytes + 1), http.StatusRequestEntityTooLarge},
		{"oversize upload", "POST", "command?name=model.step", "Bearer " + token, "", testReader(remote.MaxAssetBytes + 1), http.StatusRequestEntityTooLarge},
		{"network path", "POST", "command?name=%2Fmodel.step", "Bearer " + token, "", strings.NewReader("data"), http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := remote.Handler(t.Context(), token, true, remote.Tailscale{Users: nil, Hosts: nil}, slog.New(slog.DiscardHandler))
			headers := map[string]string{authHeader: tc.auth, "Origin": tc.origin}
			if tc.method == http.MethodPost {
				request(t, handler, "POST", "tab", strings.NewReader(tabState), headers)
				headers[remote.KeyHeader] = commandKey(t, handler, headers)
			}
			if strings.Contains(tc.path, "?") {
				headers["Content-Type"] = "application/octet-stream"
			}
			res := request(t, handler, tc.method, tc.path, tc.body, headers)
			require.Equal(t, tc.want, res.Code, "%s", res.Body.String())
		})
	}
}

type blankReader struct{}

func (blankReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = ' '
	}
	return len(p), nil
}

func testReader(n int64) io.Reader {
	return io.LimitReader(blankReader{}, n)
}

const tabState = `{"camera":{},"bodies":[]}`

func commandKey(t *testing.T, handler http.Handler, headers map[string]string) string {
	t.Helper()
	state := request(t, handler, "GET", "state", nil, headers)
	var response struct {
		Generation string `json:"generation"`
	}
	require.NoError(t, json.Unmarshal(state.Body.Bytes(), &response))
	require.NotEmpty(t, response.Generation)
	return response.Generation + "." + remote.NewRequestID()
}

type trackedReader struct {
	io.Reader
	start func()
}

func (r trackedReader) Read(p []byte) (int, error) {
	r.start()
	return r.Reader.Read(p)
}

func TestRemoteCommandResultAndDeduplication(t *testing.T) {
	handler := remote.Handler(t.Context(), "", true, remote.Tailscale{Users: nil, Hosts: nil}, slog.New(slog.DiscardHandler))
	claim := request(t, handler, "POST", "tab", strings.NewReader(tabState), nil)
	require.Equal(t, http.StatusOK, claim.Code)
	var owner struct {
		Lease string `json:"lease"`
	}
	require.NoError(t, json.Unmarshal(claim.Body.Bytes(), &owner))
	second := request(t, handler, "POST", "tab", strings.NewReader(tabState), nil)
	require.Equal(t, http.StatusConflict, second.Code)
	withoutLease := request(t, handler, "GET", "tab/next", nil, nil)
	require.Equal(t, http.StatusConflict, withoutLease.Code)
	id := commandKey(t, handler, nil)
	data := `{"op":"camera.orbit","args":{"azimuth":0.25,"elevation":0}}`
	submit := func(id, data string) *httptest.ResponseRecorder {
		return request(t, handler, "POST", "command", strings.NewReader(data), map[string]string{remote.KeyHeader: id})
	}
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() { result <- submit(id, data) }()
	tab := map[string]string{remote.TabHeader: owner.Lease, remote.KeyHeader: id}
	next := request(t, handler, "GET", "tab/next", nil, tab)
	require.Equal(t, http.StatusOK, next.Code)
	require.Equal(t, id, next.Header().Get(remote.KeyHeader))
	busy := submit(commandKey(t, handler, nil), data)
	require.Equal(t, http.StatusConflict, busy.Code)
	in, out := io.Pipe()
	defer in.Close()
	defer out.Close()
	start := make(chan struct{})
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- request(t, handler, "PUT", "tab/result", trackedReader{Reader: in, start: sync.OnceFunc(func() { close(start) })}, tab)
	}()
	<-start
	duplicate := request(t, handler, "PUT", "tab/result", trackedReader{Reader: nil,
		start: func() { panic("duplicate result body was read") }}, tab)
	require.Equal(t, http.StatusConflict, duplicate.Code)
	_, err := io.WriteString(out, `{"state":`+tabState+`}`)
	require.NoError(t, err)
	require.NoError(t, out.Close())
	complete := <-done
	require.Equal(t, http.StatusNoContent, complete.Code)
	first := <-result
	require.Equal(t, http.StatusOK, first.Code)
	retry := submit(id, data)
	require.Equal(t, first.Code, retry.Code)
	require.Equal(t, first.Body.String(), retry.Body.String())
	require.Equal(t, http.StatusConflict, submit(id, strings.Replace(data, "0.25", "0.5", 1)).Code)
	request(t, handler, "DELETE", "tab", nil, tab)
	request(t, handler, "POST", "tab", strings.NewReader(tabState), nil)
	stale := submit(id, data)
	require.Equal(t, http.StatusConflict, stale.Code)
	require.Contains(t, stale.Body.String(), "generation is stale")
}

func TestReceiptExpiresWhileRepeatBodyIsRead(t *testing.T) {
	handler := remote.Handler(t.Context(), "", true, remote.Tailscale{Users: nil, Hosts: nil}, slog.New(slog.DiscardHandler))
	claim := request(t, handler, "POST", "tab", strings.NewReader(tabState), nil)
	var owner struct {
		Lease string `json:"lease"`
	}
	require.Equal(t, http.StatusOK, claim.Code)
	require.NoError(t, json.Unmarshal(claim.Body.Bytes(), &owner))
	generation, _, _ := strings.Cut(commandKey(t, handler, nil), ".")
	expiry := time.Now().Add(2 * time.Second)
	id := fmt.Sprintf("%s.%012x%020x", generation, expiry.Add(-remote.RetryWindow).UnixMilli(), 1)
	tab := map[string]string{remote.TabHeader: owner.Lease, remote.KeyHeader: id}
	defer request(t, handler, "DELETE", "tab", nil, tab)
	const orbit = `{"op":"camera.orbit","args":{"azimuth":0.25}}`
	send := func(body io.Reader) <-chan *httptest.ResponseRecorder {
		result := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			result <- request(t, handler, "POST", "command", body, map[string]string{remote.KeyHeader: id})
		}()
		return result
	}
	first := send(strings.NewReader(orbit))
	require.Equal(t, http.StatusOK, request(t, handler, "GET", "tab/next", nil, tab).Code)
	answer := request(t, handler, "PUT", "tab/result", strings.NewReader(`{"state":`+tabState+`}`), tab)
	require.Equal(t, http.StatusNoContent, answer.Code)
	require.Equal(t, http.StatusOK, (<-first).Code)

	body, writer := io.Pipe()
	defer body.Close()
	defer writer.Close()
	started := make(chan struct{})
	repeat := send(trackedReader{Reader: body, start: sync.OnceFunc(func() { close(started) })})
	select {
	case <-started:
	case <-repeat:
		t.Fatal("the repeat did not reach the body read before expiration")
	}
	<-time.After(time.Until(expiry))
	_, err := io.WriteString(writer, orbit)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	select {
	case reply := <-repeat:
		require.Equal(t, http.StatusBadRequest, reply.Code)
		require.Contains(t, reply.Body.String(), "fresh Idempotency-Key")
	case <-time.After(time.Second):
		t.Fatal("the expired repeat waited for the renderer instead of being rejected")
	}
}

// TestTailscaleSignIn catches the Tailscale-User-Login header trusted from
// outside tailscale serve: only a listed login, sent to a listed host from a
// loopback peer to a loopback listener, skips the token, and a cross-site
// origin or an unlisted host is still refused.
func TestTailscaleSignIn(t *testing.T) {
	const (
		served = "box.example.ts.net"
		login  = "alice@example.com"
		local  = "127.0.0.1:41000"
	)
	ts := remote.Tailscale{Users: []string{login}, Hosts: []string{served}}
	for _, tc := range []struct {
		name, peer, host, login, origin string
		loopback                        bool
		want                            int
	}{
		{"signed in", local, served, login, "", true, http.StatusOK},
		{"signed in from the page", local, served, login, "https://" + served, true, http.StatusOK},
		{"mapped loopback peer", "[::ffff:127.0.0.1]:41000", served, login, "", true, http.StatusOK},
		{"host case", local, "BOX.example.ts.net", login, "", true, http.StatusOK},
		{"cross-site origin", local, served, login, "https://other.test", true, http.StatusForbidden},
		{"unlisted login", local, served, "bob@example.com", "", true, http.StatusForbidden},
		{"no login", local, served, "", "", true, http.StatusForbidden},
		{"unlisted host", local, "other.test", login, "", true, http.StatusForbidden},
		{"local host without token", local, "127.0.0.1", login, "", true, http.StatusUnauthorized},
		{"network peer", "192.0.2.1:41000", served, login, "", true, http.StatusForbidden},
		{"network listener", local, served, login, "", false, http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			handler := remote.Handler(t.Context(), token, tc.loopback, ts, slog.New(slog.DiscardHandler))
			req := httptest.NewRequestWithContext(t.Context(), "GET", "http://"+tc.host+remote.Prefix+"state", nil)
			req.RemoteAddr = tc.peer
			req.Header.Set("Tailscale-User-Login", tc.login)
			req.Header.Set("Origin", tc.origin)
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			require.Equal(t, tc.want, res.Code, "%s", res.Body.String())
		})
	}
}
