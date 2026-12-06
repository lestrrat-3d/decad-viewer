package remote_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/remote"
	"github.com/stretchr/testify/require"
)

const token = "test-token"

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
		{"bad preset", "camera.preset", `{"name":"arbitrary"}`, false},
		{"orbit", "camera.orbit", `{"azimuth":0.5,"elevation":0}`, true},
		{"orbit limit", "camera.orbit", `{"azimuth":99,"elevation":0}`, false},
		{"camera", "camera.set", `{"projection":"perspective","eye":[0,0,5],"target":[0,0,0],"up":[0,1,0],"fovY":1}`, true},
		{"camera short vector", "camera.set", `{"projection":"perspective","eye":[0,5],"target":[0,0,0],"up":[0,1,0],"fovY":1}`, false},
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
	handler := remote.Handler(t.Context(), token, true)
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
			headers := map[string]string{"Authorization": tc.auth, "Origin": tc.origin, remote.KeyHeader: remote.NewRequestID()}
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

func TestRemoteCommandResultAndDeduplication(t *testing.T) {
	handler := remote.Handler(t.Context(), "", true)
	const state = `{"camera":{},"bodies":[]}`
	claim := request(t, handler, "POST", "tab", strings.NewReader(state), nil)
	require.Equal(t, http.StatusOK, claim.Code)
	var owner struct {
		Lease string `json:"lease"`
	}
	require.NoError(t, json.Unmarshal(claim.Body.Bytes(), &owner))
	second := request(t, handler, "POST", "tab", strings.NewReader(state), nil)
	require.Equal(t, http.StatusConflict, second.Code)
	withoutLease := request(t, handler, "GET", "tab/next", nil, nil)
	require.Equal(t, http.StatusConflict, withoutLease.Code)
	id := remote.NewRequestID()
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
	busy := submit(remote.NewRequestID(), data)
	require.Equal(t, http.StatusConflict, busy.Code)
	complete := request(t, handler, "PUT", "tab/result", strings.NewReader(`{"state":`+state+`}`), tab)
	require.Equal(t, http.StatusNoContent, complete.Code)
	first := <-result
	require.Equal(t, http.StatusOK, first.Code)
	retry := submit(id, data)
	require.Equal(t, first.Code, retry.Code)
	require.Equal(t, first.Body.String(), retry.Body.String())
	require.Equal(t, http.StatusConflict, submit(id, strings.Replace(data, "0.25", "0.5", 1)).Code)
}
