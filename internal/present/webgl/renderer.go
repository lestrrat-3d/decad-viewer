//go:build js && wasm

// Package webgl is the L5 backend: it executes a drawlist.DrawList on a WebGL2
// context. It holds no geometry, camera or picking math; it uploads buffers,
// sets pipeline state and uniforms, and issues draw calls.
package webgl

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"syscall/js"

	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
)

const surfaceVertexSource = `#version 300 es
in vec3 aPos;
in vec3 aNormal;
uniform mat4 uMVP;
uniform mat3 uNormal;
uniform vec4 uClip[6];
out vec3 vNormal;
out float vClip[6];
void main() {
	vNormal = uNormal * aNormal;
	for (int i = 0; i < 6; i++) {
		vClip[i] = dot(uClip[i].xyz, aPos) - uClip[i].w;
	}
	gl_Position = uMVP * vec4(aPos, 1.0);
}
`

const surfaceFragmentSource = `#version 300 es
precision highp float;
in vec3 vNormal;
in float vClip[6];
uniform vec3 uLight;
uniform vec4 uColor;
uniform vec4 uBackColor;
uniform float uAmbient;
uniform float uDiffuse;
uniform bool uTwoSided;
out vec4 outColor;
void main() {
	for (int i = 0; i < 6; i++) {
		if (vClip[i] < 0.0) {
			discard;
		}
	}
	vec3 n = normalize(vNormal);
	vec4 base = uColor;
	if (uTwoSided && !gl_FrontFacing) {
		n = -n;
		base = uBackColor;
	}
	float lambert = max(dot(n, uLight), 0.0);
	outColor = vec4(base.rgb * (uAmbient + uDiffuse * lambert), base.a);
}
`

const lineVertexSource = `#version 300 es
in vec3 aPos;
uniform mat4 uMVP;
uniform vec4 uClip[6];
out float vClip[6];
void main() {
	for (int i = 0; i < 6; i++) {
		vClip[i] = dot(uClip[i].xyz, aPos) - uClip[i].w;
	}
	gl_Position = uMVP * vec4(aPos, 1.0);
}
`

const lineFragmentSource = `#version 300 es
precision highp float;
in float vClip[6];
uniform vec4 uColor;
out vec4 outColor;
void main() {
	for (int i = 0; i < 6; i++) {
		if (vClip[i] < 0.0) {
			discard;
		}
	}
	outColor = uColor;
}
`

// The thick line vertex shader expands each segment into a quad of uWidth
// pixels. aSide is +1 or -1 and picks the side of the segment; a vertex at the
// far end carries the negated sign because it sees the segment reversed.
const thickVertexSource = `#version 300 es
in vec3 aPos;
in vec3 aOther;
in float aSide;
uniform mat4 uMVP;
uniform vec2 uViewport;
uniform float uWidth;
uniform vec4 uClip[6];
out float vClip[6];
void main() {
	for (int i = 0; i < 6; i++) {
		vClip[i] = dot(uClip[i].xyz, aPos) - uClip[i].w;
	}
	vec4 p = uMVP * vec4(aPos, 1.0);
	vec4 q = uMVP * vec4(aOther, 1.0);
	if (p.w <= 0.0 || q.w <= 0.0) {
		gl_Position = vec4(0.0, 0.0, 2.0, 1.0);
		return;
	}
	vec2 hv = uViewport * 0.5;
	vec2 sp = p.xy / p.w * hv;
	vec2 sq = q.xy / q.w * hv;
	vec2 d = sq - sp;
	float len = length(d);
	vec2 dir = len > 0.0 ? d / len : vec2(1.0, 0.0);
	vec2 n = vec2(-dir.y, dir.x);
	vec2 off = n * aSide * uWidth * 0.5;
	gl_Position = vec4((sp + off) / hv * p.w, p.z - 0.0002 * p.w, p.w);
}
`

const (
	attribPosition = 0
	attribNormal   = 1
	attribOther    = 2
	attribSide     = 3
)

// program is a linked shader pair and its uniform locations.
type program struct {
	handle js.Value
	loc    map[string]js.Value
}

// Renderer draws draw lists on one canvas. It is not safe for concurrent use.
type Renderer struct {
	canvas  js.Value
	gl      js.Value
	surface program
	line    program
	thick   program
	// buffers maps the address of an uploaded buffer's first byte to its GL
	// buffer, so a list that shares buffers with the previous one uploads
	// nothing.
	buffers map[*byte]js.Value
}

// New creates a renderer on canvas. preserveDrawingBuffer keeps the frame
// readable after it is presented, which tests need.
func New(canvas js.Value, preserveDrawingBuffer bool) (*Renderer, error) {
	attrs := js.Global().Get("Object").New()
	attrs.Set("preserveDrawingBuffer", preserveDrawingBuffer)
	attrs.Set("antialias", false)
	attrs.Set("stencil", true)
	gl := canvas.Call("getContext", "webgl2", attrs)
	if gl.IsNull() || gl.IsUndefined() {
		return nil, fmt.Errorf("webgl: WebGL2 is not available")
	}
	r := new(Renderer)
	r.canvas = canvas
	r.gl = gl
	r.buffers = map[*byte]js.Value{}
	var err error
	if r.surface, err = r.link(surfaceVertexSource, surfaceFragmentSource,
		[]string{"uMVP", "uNormal", "uLight", "uColor", "uBackColor", "uAmbient", "uDiffuse", "uTwoSided", "uClip"}); err != nil {
		return nil, err
	}
	if r.line, err = r.link(lineVertexSource, lineFragmentSource, []string{"uMVP", "uColor", "uClip"}); err != nil {
		return nil, err
	}
	if r.thick, err = r.link(thickVertexSource, lineFragmentSource, []string{"uMVP", "uColor", "uViewport", "uWidth", "uClip"}); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Renderer) link(vertexSrc, fragmentSrc string, uniforms []string) (program, error) {
	gl := r.gl
	vs, err := r.compile(gl.Get("VERTEX_SHADER"), vertexSrc)
	if err != nil {
		return program{}, err
	}
	fs, err := r.compile(gl.Get("FRAGMENT_SHADER"), fragmentSrc)
	if err != nil {
		return program{}, err
	}
	p := gl.Call("createProgram")
	gl.Call("attachShader", p, vs)
	gl.Call("attachShader", p, fs)
	gl.Call("bindAttribLocation", p, attribPosition, "aPos")
	gl.Call("bindAttribLocation", p, attribNormal, "aNormal")
	gl.Call("bindAttribLocation", p, attribOther, "aOther")
	gl.Call("bindAttribLocation", p, attribSide, "aSide")
	gl.Call("linkProgram", p)
	if !gl.Call("getProgramParameter", p, gl.Get("LINK_STATUS")).Bool() {
		return program{}, fmt.Errorf("webgl: link program: %s", gl.Call("getProgramInfoLog", p).String())
	}
	out := program{handle: p, loc: map[string]js.Value{}}
	for _, name := range uniforms {
		out.loc[name] = gl.Call("getUniformLocation", p, name)
	}
	return out, nil
}

func (r *Renderer) compile(kind js.Value, source string) (js.Value, error) {
	sh := r.gl.Call("createShader", kind)
	r.gl.Call("shaderSource", sh, source)
	r.gl.Call("compileShader", sh)
	if !r.gl.Call("getShaderParameter", sh, r.gl.Get("COMPILE_STATUS")).Bool() {
		return js.Undefined(), fmt.Errorf("webgl: compile shader: %s", r.gl.Call("getShaderInfoLog", sh).String())
	}
	return sh, nil
}

// Size returns the framebuffer size in pixels.
func (r *Renderer) Size() (width, height int) {
	return r.gl.Get("drawingBufferWidth").Int(), r.gl.Get("drawingBufferHeight").Int()
}

// Info returns the unmasked renderer string, or the plain renderer string when
// the browser hides it.
func (r *Renderer) Info() string {
	gl := r.gl
	ext := gl.Call("getExtension", "WEBGL_debug_renderer_info")
	if ext.IsNull() || ext.IsUndefined() {
		return gl.Call("getParameter", gl.Get("RENDERER")).String()
	}
	return gl.Call("getParameter", ext.Get("UNMASKED_RENDERER_WEBGL")).String()
}

var errContextLost = errors.New("webgl: context lost")

// Draw executes list on the whole framebuffer. It returns an error if the
// context is lost or WebGL reports another draw error.
func (r *Renderer) Draw(list drawlist.DrawList) error {
	gl := r.gl
	if gl.Call("isContextLost").Bool() {
		return errContextLost
	}
	w, h := r.Size()
	gl.Call("viewport", 0, 0, w, h)
	gl.Call("clearColor", list.ClearColor[0], list.ClearColor[1], list.ClearColor[2], list.ClearColor[3])
	gl.Call("clearDepth", 1)
	gl.Call("clearStencil", 0)
	gl.Call("depthMask", true)
	gl.Call("colorMask", true, true, true, true)
	gl.Call("clear", gl.Get("COLOR_BUFFER_BIT").Int()|gl.Get("DEPTH_BUFFER_BIT").Int()|gl.Get("STENCIL_BUFFER_BIT").Int())

	handles := r.sync(list.Buffers)
	for _, pass := range list.Passes {
		for _, c := range pass.Calls {
			r.drawCall(handles, c)
		}
	}
	if code := gl.Call("getError").Int(); code != 0 {
		return fmt.Errorf("webgl: error 0x%x while drawing", code)
	}
	if gl.Call("isContextLost").Bool() {
		return errContextLost
	}
	return nil
}

// sync uploads the buffers the renderer has not seen, frees the ones the list
// no longer holds, and returns the GL buffer of each list entry.
func (r *Renderer) sync(buffers []drawlist.Buffer) []js.Value {
	gl := r.gl
	handles := make([]js.Value, len(buffers))
	live := map[*byte]struct{}{}
	for i, b := range buffers {
		if len(b.Data) == 0 {
			handles[i] = js.Null()
			continue
		}
		key := &b.Data[0]
		live[key] = struct{}{}
		if h, ok := r.buffers[key]; ok {
			handles[i] = h
			continue
		}
		h := gl.Call("createBuffer")
		target := gl.Get("ARRAY_BUFFER")
		if b.Target == drawlist.ElementArrayBuffer {
			target = gl.Get("ELEMENT_ARRAY_BUFFER")
		}
		gl.Call("bindBuffer", target, h)
		gl.Call("bufferData", target, uint8Array(b.Data), gl.Get("STATIC_DRAW"))
		r.buffers[key] = h
		handles[i] = h
	}
	for key, h := range r.buffers {
		if _, ok := live[key]; !ok {
			gl.Call("deleteBuffer", h)
			delete(r.buffers, key)
		}
	}
	return handles
}

func (r *Renderer) drawCall(handles []js.Value, c drawlist.Call) {
	gl := r.gl
	r.setState(c.State)

	p := r.surface
	switch c.State.Program {
	case drawlist.ProgramLine:
		p = r.line
	case drawlist.ProgramThickLine:
		p = r.thick
	case drawlist.ProgramSurface:
	}
	gl.Call("useProgram", p.handle)
	u := c.Uniforms
	gl.Call("uniformMatrix4fv", p.loc["uMVP"], false, float32Array(u.MVP[:]))
	gl.Call("uniform4fv", p.loc["uColor"], float32Array(u.Color[:]))
	clips := make([]float32, 0, 4*drawlist.MaxSections)
	clips = append(clips, u.Clip[:]...)
	for _, c := range u.ClipMore {
		clips = append(clips, c[:]...)
	}
	gl.Call("uniform4fv", p.loc["uClip"], float32Array(clips))
	if c.State.Program == drawlist.ProgramThickLine {
		gl.Call("uniform2fv", p.loc["uViewport"], float32Array(u.Viewport[:]))
		gl.Call("uniform1f", p.loc["uWidth"], u.Width)
	}
	if c.State.Program == drawlist.ProgramSurface {
		gl.Call("uniformMatrix3fv", p.loc["uNormal"], false, float32Array(u.Normal[:]))
		gl.Call("uniform3fv", p.loc["uLight"], float32Array(u.Light[:]))
		gl.Call("uniform4fv", p.loc["uBackColor"], float32Array(u.BackColor[:]))
		gl.Call("uniform1f", p.loc["uAmbient"], u.Ambient)
		gl.Call("uniform1f", p.loc["uDiffuse"], u.Diffuse)
		gl.Call("uniform1i", p.loc["uTwoSided"], boolInt(c.State.TwoSided))
	}

	gl.Call("bindBuffer", gl.Get("ARRAY_BUFFER"), handles[c.VertexBuffer])
	gl.Call("enableVertexAttribArray", attribPosition)
	gl.Call("vertexAttribPointer", attribPosition, 3, gl.Get("FLOAT"), false, c.Stride, c.PositionOffset)
	if c.NormalOffset >= 0 {
		gl.Call("enableVertexAttribArray", attribNormal)
		gl.Call("vertexAttribPointer", attribNormal, 3, gl.Get("FLOAT"), false, c.Stride, c.NormalOffset)
	} else {
		gl.Call("disableVertexAttribArray", attribNormal)
	}
	if c.OtherOffset >= 0 {
		gl.Call("enableVertexAttribArray", attribOther)
		gl.Call("vertexAttribPointer", attribOther, 3, gl.Get("FLOAT"), false, c.Stride, c.OtherOffset)
		gl.Call("enableVertexAttribArray", attribSide)
		gl.Call("vertexAttribPointer", attribSide, 1, gl.Get("FLOAT"), false, c.Stride, c.SideOffset)
	} else {
		gl.Call("disableVertexAttribArray", attribOther)
		gl.Call("disableVertexAttribArray", attribSide)
	}

	switch c.Mode {
	case drawlist.Lines:
		gl.Call("drawArrays", gl.Get("LINES"), 0, c.Count)
		return
	case drawlist.TriangleList:
		gl.Call("drawArrays", gl.Get("TRIANGLES"), 0, c.Count)
		return
	case drawlist.Triangles:
	}
	gl.Call("bindBuffer", gl.Get("ELEMENT_ARRAY_BUFFER"), handles[c.IndexBuffer])
	gl.Call("drawElements", gl.Get("TRIANGLES"), c.Count, gl.Get("UNSIGNED_INT"), c.IndexOffset)
}

func (r *Renderer) setState(s drawlist.State) {
	gl := r.gl
	toggle := func(capability string, on bool) {
		if on {
			gl.Call("enable", gl.Get(capability))
			return
		}
		gl.Call("disable", gl.Get(capability))
	}
	toggle("DEPTH_TEST", s.DepthTest)
	toggle("CULL_FACE", s.CullBack || s.CullFront)
	toggle("POLYGON_OFFSET_FILL", s.PolygonOffset)
	toggle("BLEND", s.Overlay)
	if s.Overlay {
		gl.Call("blendFunc", gl.Get("SRC_ALPHA"), gl.Get("ONE_MINUS_SRC_ALPHA"))
		gl.Call("depthFunc", gl.Get("LEQUAL"))
	} else {
		gl.Call("depthFunc", gl.Get("LESS"))
	}
	counting := s.Stencil == drawlist.StencilCountBack || s.Stencil == drawlist.StencilCountFront ||
		s.Stencil == drawlist.StencilReset
	gl.Call("depthMask", !s.Overlay && !counting)
	if s.CullBack {
		gl.Call("cullFace", gl.Get("BACK"))
	}
	if s.CullFront {
		gl.Call("cullFace", gl.Get("FRONT"))
	}
	r.setStencil(s.Stencil)
	if s.PolygonOffset {
		gl.Call("polygonOffset", s.OffsetFactor, s.OffsetUnits)
	}
}

// setStencil sets the stencil test and the colour mask for a stencil mode.
func (r *Renderer) setStencil(m drawlist.StencilMode) {
	gl := r.gl
	colour := m != drawlist.StencilCountBack && m != drawlist.StencilCountFront && m != drawlist.StencilReset
	gl.Call("colorMask", colour, colour, colour, colour)
	if m == drawlist.StencilNone {
		gl.Call("disable", gl.Get("STENCIL_TEST"))
		return
	}
	gl.Call("enable", gl.Get("STENCIL_TEST"))
	switch m {
	case drawlist.StencilCountBack:
		gl.Call("stencilFunc", gl.Get("ALWAYS"), 0, 0xff)
		gl.Call("stencilOp", gl.Get("KEEP"), gl.Get("KEEP"), gl.Get("INCR_WRAP"))
	case drawlist.StencilCountFront:
		gl.Call("stencilFunc", gl.Get("ALWAYS"), 0, 0xff)
		gl.Call("stencilOp", gl.Get("KEEP"), gl.Get("KEEP"), gl.Get("DECR_WRAP"))
	case drawlist.StencilCap, drawlist.StencilReset:
		gl.Call("stencilFunc", gl.Get("NOTEQUAL"), 0, 0xff)
		gl.Call("stencilOp", gl.Get("KEEP"), gl.Get("ZERO"), gl.Get("ZERO"))
	case drawlist.StencilNone:
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// uint8Array copies b into a new Uint8Array.
func uint8Array(b []byte) js.Value {
	arr := js.Global().Get("Uint8Array").New(len(b))
	js.CopyBytesToJS(arr, b)
	return arr
}

// float32Array copies f into a new Float32Array.
func float32Array(f []float32) js.Value {
	raw := make([]byte, 0, 4*len(f))
	for _, v := range f {
		raw = binary.LittleEndian.AppendUint32(raw, math.Float32bits(v))
	}
	bytes := uint8Array(raw)
	return js.Global().Get("Float32Array").New(bytes.Get("buffer"))
}

// Pixels reads the framebuffer back as RGBA bytes with rows top-down, which is
// the flip of readPixels' bottom-up order. The result is a plain object with
// width, height and a Uint8Array rgba.
func (r *Renderer) Pixels() js.Value {
	gl := r.gl
	w, h := r.Size()
	raw := js.Global().Get("Uint8Array").New(w * h * 4)
	gl.Call("readPixels", 0, 0, w, h, gl.Get("RGBA"), gl.Get("UNSIGNED_BYTE"), raw)

	flipped := js.Global().Get("Uint8Array").New(w * h * 4)
	stride := w * 4
	for y := range h {
		flipped.Call("set", raw.Call("subarray", y*stride, (y+1)*stride), (h-1-y)*stride)
	}
	out := js.Global().Get("Object").New()
	out.Set("width", w)
	out.Set("height", h)
	out.Set("rgba", flipped)
	return out
}

// Read reads the framebuffer back as RGBA bytes with rows top-down. Call it in
// the same task as Draw: a browser may clear the drawing buffer once it has
// presented the frame unless the context preserves it.
func (r *Renderer) Read() (width, height int, rgba []byte) {
	gl := r.gl
	w, h := r.Size()
	raw := js.Global().Get("Uint8Array").New(w * h * 4)
	gl.Call("readPixels", 0, 0, w, h, gl.Get("RGBA"), gl.Get("UNSIGNED_BYTE"), raw)
	bottomUp := make([]byte, w*h*4)
	js.CopyBytesToGo(bottomUp, raw)
	out := make([]byte, len(bottomUp))
	stride := w * 4
	for y := range h {
		copy(out[y*stride:(y+1)*stride], bottomUp[(h-1-y)*stride:(h-y)*stride])
	}
	return w, h, out
}
