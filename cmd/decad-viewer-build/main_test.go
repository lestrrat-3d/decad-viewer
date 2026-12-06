package main

import (
	"strings"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/web"
	"github.com/stretchr/testify/require"
)

func TestMakePageChecksMarkers(t *testing.T) {
	page, err := makePage(string(web.Index), "runtime", "wasm")
	require.NoError(t, err)
	require.Contains(t, page, "DecompressionStream")
	require.NotContains(t, page, `<script src="wasm_exec.js"></script>`)
	_, err = makePage(strings.Replace(string(web.Index), "async function instantiate(go) {", "", 1), "runtime", "wasm")
	require.ErrorContains(t, err, "instantiate markers")
	_, err = makePage(string(web.Index), "</script>", "wasm")
	require.ErrorContains(t, err, "closing script tag")
}
