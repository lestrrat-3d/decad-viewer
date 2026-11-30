// Package web holds the static page that hosts the wasm viewer.
package web

import _ "embed"

// Index is the page: a full-window canvas, a file input and a status line. It
// loads wasm_exec.js and decad-viewer.wasm from its own directory, and the body
// at ?body=<url> or body.dcs when present.
//
//go:embed index.html
var Index []byte
