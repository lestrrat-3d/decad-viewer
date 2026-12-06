//go:build !js

package remote_test

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lestrrat-3d/decad-viewer/internal/remote"
	"github.com/stretchr/testify/require"
)

func TestRemoteEventsStartWithStateAndPublishRendererChange(t *testing.T) {
	handler := remote.Handler(t.Context(), "", true)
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
		if stream.Text() == "event: renderer.changed" {
			return
		}
	}
	require.Fail(t, "renderer.changed was not delivered", "scanner error: %v", stream.Err())
}
