//go:build !js

package remote_test

import (
	"bufio"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lestrrat-3d/decad-viewer/internal/remote"
	"github.com/stretchr/testify/require"
)

func TestRemoteEventsStartWithStateAndPublishRendererChange(t *testing.T) {
	handler := remote.Handler(t.Context(), "", true, remote.Tailscale{Users: nil, Hosts: nil}, slog.New(slog.DiscardHandler))
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+remote.Prefix+"events", http.NoBody)
	require.NoError(t, err)
	res, err := server.Client().Do(req)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, "text/event-stream", res.Header.Get("Content-Type"))
	stream := bufio.NewScanner(res.Body)
	require.True(t, stream.Scan())
	require.Equal(t, "event: state", stream.Text())
	claim := request(t, handler, http.MethodPost, "tab", strings.NewReader(`{"camera":{},"bodies":[]}`), nil)
	require.Equal(t, http.StatusOK, claim.Code)
	for stream.Scan() {
		if strings.HasPrefix(stream.Text(), `data: {"online":true,`) {
			return
		}
	}
	require.Fail(t, "the connected state was not delivered", "scanner error: %v", stream.Err())
}

func TestEventSlotReleasedOnCancel(t *testing.T) {
	broker := remote.Handler(t.Context(), "", true, remote.Tailscale{Users: nil, Hosts: nil}, slog.New(slog.DiscardHandler))
	server := httptest.NewServer(broker)
	t.Cleanup(server.Close)
	open := func(ctx context.Context) *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+remote.Prefix+"events", http.NoBody)
		require.NoError(t, err)
		res, err := server.Client().Do(req)
		require.NoError(t, err)
		return res
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	for range 8 {
		res := open(ctx)
		defer res.Body.Close()
		require.Equal(t, http.StatusOK, res.StatusCode)
	}
	full := open(t.Context())
	require.NoError(t, full.Body.Close())
	require.Equal(t, http.StatusTooManyRequests, full.StatusCode)
	cancel()
	require.Eventually(t, func() bool {
		next := open(t.Context())
		_ = next.Body.Close()
		return next.StatusCode == http.StatusOK
	}, time.Second, 20*time.Millisecond)
}
