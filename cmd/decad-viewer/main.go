//go:build js && wasm

// Command decad-viewer is the browser program: it draws decad bodies with
// WebGL2 on the canvas with id "view" and exposes globalThis.decadViewer.load,
// which takes a Uint8Array of body frames and returns a promise.
package main

import (
	"fmt"
	"os"
	"syscall/js"
)

func main() {
	canvas := js.Global().Get("document").Call("getElementById", "view")
	if canvas.IsNull() || canvas.IsUndefined() {
		fmt.Fprintln(os.Stderr, "decad-viewer: the page has no canvas with id \"view\"")
		return
	}
	a, err := newApp(canvas)
	if err != nil {
		js.Global().Set("decadViewerError", err.Error())
		fmt.Fprintln(os.Stderr, "decad-viewer:", err)
		return
	}
	a.install()
	registerTestHook(a)
	a.schedule()

	// Keep the program alive: every handler is a js.Func callback.
	select {}
}
