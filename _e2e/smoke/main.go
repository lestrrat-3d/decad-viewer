//go:build js && wasm

// Command smoke is the browser harness gate: a Go WASM program that draws one
// triangle with WebGL2 and exposes render, pixels and rendererInfo on
// globalThis.decadViewerTest.
package main

import (
	"fmt"
	"syscall/js"
)

const (
	canvasSize = 64

	vertexSource = `#version 300 es
in vec2 pos;
void main() {
	gl_Position = vec4(pos, 0.0, 1.0);
}
`
	fragmentSource = `#version 300 es
precision highp float;
out vec4 color;
void main() {
	color = vec4(200.0 / 255.0, 40.0 / 255.0, 40.0 / 255.0, 1.0);
}
`
)

// renderer holds the WebGL2 state the exported functions share.
type renderer struct {
	gl      js.Value
	program js.Value
	buffer  js.Value
}

func main() {
	r, err := newRenderer()
	if err != nil {
		js.Global().Set("decadViewerSmokeError", err.Error())
		select {}
	}

	hook := js.Global().Get("Object").New()
	hook.Set("render", js.FuncOf(func(js.Value, []js.Value) any {
		r.render()
		return nil
	}))
	hook.Set("pixels", js.FuncOf(func(js.Value, []js.Value) any {
		return r.pixels()
	}))
	hook.Set("rendererInfo", js.FuncOf(func(js.Value, []js.Value) any {
		return r.rendererInfo()
	}))
	js.Global().Set("decadViewerTest", hook)

	select {}
}

func newRenderer() (*renderer, error) {
	doc := js.Global().Get("document")
	canvas := doc.Call("createElement", "canvas")
	canvas.Set("width", canvasSize)
	canvas.Set("height", canvasSize)
	doc.Get("body").Call("appendChild", canvas)

	attrs := js.Global().Get("Object").New()
	attrs.Set("preserveDrawingBuffer", true)
	attrs.Set("antialias", false)
	gl := canvas.Call("getContext", "webgl2", attrs)
	if gl.IsNull() || gl.IsUndefined() {
		return nil, fmt.Errorf("webgl2 context unavailable")
	}

	r := &renderer{gl: gl, program: js.Undefined(), buffer: js.Undefined()}
	vs, err := r.compile(gl.Get("VERTEX_SHADER"), vertexSource)
	if err != nil {
		return nil, err
	}
	fs, err := r.compile(gl.Get("FRAGMENT_SHADER"), fragmentSource)
	if err != nil {
		return nil, err
	}

	r.program = gl.Call("createProgram")
	gl.Call("attachShader", r.program, vs)
	gl.Call("attachShader", r.program, fs)
	gl.Call("bindAttribLocation", r.program, 0, "pos")
	gl.Call("linkProgram", r.program)
	if !gl.Call("getProgramParameter", r.program, gl.Get("LINK_STATUS")).Bool() {
		return nil, fmt.Errorf("link program: %s", gl.Call("getProgramInfoLog", r.program).String())
	}

	// One triangle larger than the top-right quadrant, so clipping to the
	// viewport leaves the whole quadrant covered.
	verts := js.Global().Get("Float32Array").New(6)
	for i, v := range []float64{0, 0, 2, 0, 0, 2} {
		verts.SetIndex(i, v)
	}
	r.buffer = gl.Call("createBuffer")
	gl.Call("bindBuffer", gl.Get("ARRAY_BUFFER"), r.buffer)
	gl.Call("bufferData", gl.Get("ARRAY_BUFFER"), verts, gl.Get("STATIC_DRAW"))
	return r, nil
}

func (r *renderer) compile(kind js.Value, source string) (js.Value, error) {
	sh := r.gl.Call("createShader", kind)
	r.gl.Call("shaderSource", sh, source)
	r.gl.Call("compileShader", sh)
	if !r.gl.Call("getShaderParameter", sh, r.gl.Get("COMPILE_STATUS")).Bool() {
		return js.Undefined(), fmt.Errorf("compile shader: %s", r.gl.Call("getShaderInfoLog", sh).String())
	}
	return sh, nil
}

func (r *renderer) render() {
	gl := r.gl
	gl.Call("viewport", 0, 0, canvasSize, canvasSize)
	gl.Call("clearColor", 16.0/255, 32.0/255, 64.0/255, 1)
	gl.Call("clear", gl.Get("COLOR_BUFFER_BIT"))
	gl.Call("useProgram", r.program)
	gl.Call("bindBuffer", gl.Get("ARRAY_BUFFER"), r.buffer)
	gl.Call("enableVertexAttribArray", 0)
	gl.Call("vertexAttribPointer", 0, 2, gl.Get("FLOAT"), false, 0, 0)
	gl.Call("drawArrays", gl.Get("TRIANGLES"), 0, 3)
}

// pixels reads the framebuffer back with rows top-down.
func (r *renderer) pixels() any {
	gl := r.gl
	raw := js.Global().Get("Uint8Array").New(canvasSize * canvasSize * 4)
	gl.Call("readPixels", 0, 0, canvasSize, canvasSize, gl.Get("RGBA"), gl.Get("UNSIGNED_BYTE"), raw)

	flipped := js.Global().Get("Uint8Array").New(canvasSize * canvasSize * 4)
	stride := canvasSize * 4
	for y := range canvasSize {
		row := raw.Call("subarray", y*stride, (y+1)*stride)
		flipped.Call("set", row, (canvasSize-1-y)*stride)
	}

	out := js.Global().Get("Object").New()
	out.Set("width", canvasSize)
	out.Set("height", canvasSize)
	out.Set("rgba", flipped)
	return out
}

func (r *renderer) rendererInfo() any {
	gl := r.gl
	ext := gl.Call("getExtension", "WEBGL_debug_renderer_info")
	if ext.IsNull() || ext.IsUndefined() {
		return gl.Call("getParameter", gl.Get("RENDERER")).String()
	}
	return gl.Call("getParameter", ext.Get("UNMASKED_RENDERER_WEBGL")).String()
}
