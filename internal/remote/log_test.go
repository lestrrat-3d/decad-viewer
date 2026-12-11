package remote_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/remote"
	"github.com/stretchr/testify/require"
)

// syncBuffer is a log sink the handler and the test can share.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) lines() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Split(strings.TrimSpace(b.buf.String()), "\n")
}

// line returns the first log line holding every part, or "" when none does.
func line(lines []string, parts ...string) string {
	for _, l := range lines {
		match := true
		for _, p := range parts {
			if !strings.Contains(l, p) {
				match = false
				break
			}
		}
		if match {
			return l
		}
	}
	return ""
}

// TestRemoteLogsRendererAndCommands catches a failing renderer that leaves no
// trace in the server log: the connection, each command's stages with its op,
// size and status, and the disconnection with its reason must be logged, and
// neither the token nor the lease may appear.
func TestRemoteLogsRendererAndCommands(t *testing.T) {
	var sink syncBuffer
	handler := remote.Handler(t.Context(), token, true, remote.Tailscale{Users: nil, Hosts: nil}, slog.New(slog.NewTextHandler(&sink, nil)))
	auth := map[string]string{authHeader: "Bearer " + token, "User-Agent": "test-phone/1 " + token}
	claim := request(t, handler, "POST", "tab", strings.NewReader(tabState), auth)
	require.Equal(t, http.StatusOK, claim.Code)
	var owner struct {
		Lease string `json:"lease"`
	}
	require.NoError(t, json.Unmarshal(claim.Body.Bytes(), &owner))
	id := commandKey(t, handler, auth)
	upload := map[string]string{authHeader: auth[authHeader], remote.KeyHeader: id,
		"Content-Type": "application/octet-stream"}
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		result <- request(t, handler, "POST", "command?name=part.dcs&append=true", strings.NewReader("12345"), upload)
	}()
	tab := map[string]string{authHeader: auth[authHeader], remote.TabHeader: owner.Lease, remote.KeyHeader: id}
	next := request(t, handler, "GET", "tab/next", nil, tab)
	require.Equal(t, http.StatusOK, next.Code)
	answer := request(t, handler, "PUT", "tab/result", strings.NewReader(`{"state":`+tabState+`,"error":"bad frame"}`), tab)
	require.Equal(t, http.StatusNoContent, answer.Code)
	require.Equal(t, http.StatusUnprocessableEntity, (<-result).Code)
	require.Equal(t, http.StatusNoContent, request(t, handler, "DELETE", "tab", nil, tab).Code)

	lines := sink.lines()
	require.NotEmpty(t, line(lines, `msg="renderer connected"`, `userAgent="test-phone/1 [redacted]"`), "%d log lines", len(lines))
	require.NotEmpty(t, line(lines, `msg="command admitted"`, "op=body.load", "bytes=5"))
	require.NotEmpty(t, line(lines, `msg="command delivered"`, "op=body.load", "bytes=5"))
	require.NotEmpty(t, line(lines, `msg="command finished"`, "op=body.load", "bytes=5", "status=422"))
	require.NotEmpty(t, line(lines, `msg="renderer disconnected"`, `reason="the tab released the lease"`))
	require.Empty(t, line(lines, token), "the token reached the log")
	require.Empty(t, line(lines, owner.Lease), "the lease reached the log")
}

// TestRemoteLogsPendingCommandOnDisconnect catches a disconnection that hides
// which command it cut short.
func TestRemoteLogsPendingCommandOnDisconnect(t *testing.T) {
	var sink syncBuffer
	handler := remote.Handler(t.Context(), "", true, remote.Tailscale{Users: nil, Hosts: nil}, slog.New(slog.NewTextHandler(&sink, nil)))
	claim := request(t, handler, "POST", "tab", strings.NewReader(tabState), nil)
	var owner struct {
		Lease string `json:"lease"`
	}
	require.NoError(t, json.Unmarshal(claim.Body.Bytes(), &owner))
	id := commandKey(t, handler, nil)
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		result <- request(t, handler, "POST", "command", strings.NewReader(`{"op":"camera.fit","args":{}}`),
			map[string]string{remote.KeyHeader: id})
	}()
	tab := map[string]string{remote.TabHeader: owner.Lease}
	require.Equal(t, http.StatusOK, request(t, handler, "GET", "tab/next", nil, tab).Code)
	request(t, handler, "DELETE", "tab", nil, tab)
	reply := <-result
	require.Equal(t, http.StatusConflict, reply.Code)
	require.Contains(t, reply.Body.String(), "renderer disconnected")
	require.NotEmpty(t, line(sink.lines(), `msg="renderer disconnected"`, `reason="the tab released the lease"`,
		"pendingOp=camera.fit", "pendingDelivered=true"))
}

// TestRemotePageReport catches page reports that are lost, that carry the
// token into the log, or that flood it.
func TestRemotePageReport(t *testing.T) {
	var sink syncBuffer
	handler := remote.Handler(t.Context(), token, true, remote.Tailscale{Users: nil, Hosts: nil}, slog.New(slog.NewTextHandler(&sink, nil)))
	auth := map[string]string{authHeader: "Bearer " + token}
	send := func(body string, headers map[string]string) int {
		return request(t, handler, "POST", "tab/log", strings.NewReader(body), headers).Code
	}
	require.Equal(t, http.StatusUnauthorized, send(`{"tab":"a1","event":"go-exit","detail":"x"}`, nil))
	require.Equal(t, http.StatusBadRequest, send(`{"tab":"a1","unknown":1}`, auth))
	require.Equal(t, http.StatusRequestEntityTooLarge,
		send(`{"tab":"a1","event":"error","detail":"`+strings.Repeat("x", 9000)+`"}`, auth))
	detail := "fatal error: out of memory\n\x1b[31mtoken " + token + " " + strings.Repeat("é", 3000)
	data, err := json.Marshal(map[string]string{"tab": "a1", "event": "go-exit", "detail": detail})
	require.NoError(t, err)
	require.Equal(t, http.StatusNoContent, send(string(data), auth))
	got := line(sink.lines(), `msg="page report"`, "tab=a1", "event=go-exit")
	require.NotEmpty(t, got)
	require.Contains(t, got, `fatal error: out of memory\n?[31mtoken [redacted]`)
	require.NotContains(t, got, token)
	require.Less(t, len(got), 4300, "the detail was not bounded")
	require.Contains(t, got, "é…", "the detail was not cut on a character boundary")
	accepted := 1
	for send(`{"tab":"a1","event":"visibility","detail":"hidden"}`, auth) == http.StatusNoContent {
		accepted++
		require.LessOrEqual(t, accepted, 60, "reports were not limited")
	}
	require.Equal(t, 60, accepted)
}
