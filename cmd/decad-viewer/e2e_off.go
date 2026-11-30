//go:build js && wasm && !e2e

package main

// e2eBuild is false in the shipped program: the drawing buffer is not kept
// after presenting, and no test hook is registered.
const e2eBuild = false

func registerTestHook(*app) {}
