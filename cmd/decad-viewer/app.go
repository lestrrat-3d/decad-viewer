//go:build js && wasm

package main

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"sync"
	"syscall/js"
	"time"

	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/output"
	"github.com/lestrrat-3d/decad-viewer/internal/present/guard"
	"github.com/lestrrat-3d/decad-viewer/internal/present/webgl"
	"github.com/lestrrat-3d/decad-viewer/internal/remote"
	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/decad-viewer/internal/session"
)

// app is the browser program: it forwards DOM events to the session and draws
// what the session returns. It holds no geometry, camera or gesture math. The
// session changes only under mu; DOM handlers and the load goroutine both take
// it.
type app struct {
	g      guard.Guard
	canvas js.Value
	r      *webgl.Renderer

	mu sync.Mutex
	s  *session.Session

	frame        js.Func
	lastHover    string
	framePending bool
	// lastTick is the time of the previous animation frame in ms, or -1 when the
	// animation was not running.
	lastTick float64
}

func newApp(canvas js.Value) (*app, error) {
	r, err := webgl.New(canvas, e2eBuild)
	if err != nil {
		return nil, err
	}
	a := new(app)
	a.canvas = canvas
	a.r = r
	a.s = session.New()
	a.lastTick = -1
	a.frame = js.FuncOf(func(_ js.Value, args []js.Value) any {
		a.framePending = false
		if msg := a.g.Do(func() {
			animating := a.advance(args)
			if err := a.render(); err != nil {
				js.Global().Get("console").Call("error", err.Error())
			}
			if animating {
				a.schedule()
				a.notify()
			}
		}); msg != "" {
			js.Global().Get("console").Call("error", msg)
		}
		return nil
	})
	return a, nil
}

// dpr returns the device pixel ratio, or 1 when the browser reports nonsense.
func dpr() float64 {
	v := js.Global().Get("devicePixelRatio").Float()
	if !(v >= 1) || math.IsInf(v, 0) {
		return 1
	}
	return v
}

// resize makes the framebuffer as large as the canvas's CSS box in device
// pixels. It does nothing for a canvas without a box, which keeps its
// attribute size.
func (a *app) resize() {
	ratio := dpr()
	w := int(math.Round(a.canvas.Get("clientWidth").Float() * ratio))
	h := int(math.Round(a.canvas.Get("clientHeight").Float() * ratio))
	if w < 1 || h < 1 {
		return
	}
	if a.canvas.Get("width").Int() != w {
		a.canvas.Set("width", w)
	}
	if a.canvas.Get("height").Int() != h {
		a.canvas.Set("height", h)
	}
}

// viewport returns the framebuffer size.
func (a *app) viewport() scene.Viewport {
	w, h := a.r.Size()
	return scene.Viewport{Width: float64(w), Height: float64(h)}
}

// render draws one frame now.
func (a *app) render() error {
	a.resize()
	a.mu.Lock()
	a.s.SetViewport(a.viewport())
	err := a.drawSession(a.s)
	hover, changed := a.recordHover()
	a.mu.Unlock()
	if changed {
		a.notifyHover(hover)
	}
	return err
}

func (a *app) drawSession(s *session.Session) error {
	return a.r.Draw(s.Frame())
}

// recordHover updates the last emitted hover text while holding a.mu.
func (a *app) recordHover() (string, bool) {
	hover := a.s.HoverJSON()
	changed := hover != a.lastHover
	a.lastHover = hover
	return hover, changed
}

// notifyHover calls decadViewer.onhover with the hover text. It must not be
// called with a.mu held.
func (a *app) notifyHover(text string) {
	if f := js.Global().Get("decadViewer").Get("onhover"); f.Type() == js.TypeFunction {
		f.Invoke(text)
	}
}

// advance moves the animated section planes by the time since the last frame
// and reports whether the animation goes on. args[0] is the frame's time in ms.
func (a *app) advance(args []js.Value) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.s.Animating() {
		a.lastTick = -1
		return false
	}
	if len(args) > 0 && args[0].Type() == js.TypeNumber {
		now := args[0].Float()
		if a.lastTick >= 0 {
			a.s.Advance(time.Duration((now - a.lastTick) * float64(time.Millisecond)))
		}
		a.lastTick = now
	}
	return true
}

// schedule asks for a frame on the next animation tick.
func (a *app) schedule() {
	if a.framePending {
		return
	}
	a.framePending = true
	js.Global().Call("requestAnimationFrame", a.frame)
}

// loadBytes decodes data and, only if every step succeeds, replaces the shown
// scene, or appends to it when add is set. A failure leaves the previous scene
// and camera untouched. name labels the bodies. chordMM is the tessellation chord
// for wire frames and the chord STEP edges are cut at; zero keeps the defaults
// (0.1 mm for frames, decad's 0.01 mm for STEP).
func (a *app) loadBytes(data []byte, name string, add bool, chordMM float64, network bool) (int, error) {
	ctx := context.Background()
	lim := load.DefaultLimits()
	if network {
		lim.MaxInputBytes = remote.MaxAssetBytes
		lim.MaxDecodedBytes = 128 << 20
		lim.MaxTriangles = remote.MaxTriangles
		lim.MaxTotalTriangles = remote.MaxSceneTriangles
		lim.MaxBodies = remote.MaxBodies
	}
	if chordMM != 0 {
		lim.ChordMM, lim.STEPChord = chordMM, chordMM
	}
	bodies, err := load.Decode(ctx, bytes.NewReader(data), lim)
	if err != nil {
		return 0, err
	}
	names := make([]string, len(bodies))
	for i := range names {
		names[i] = name
		if name != "" && len(bodies) > 1 {
			names[i] = fmt.Sprintf("%s #%d", name, i+1)
		}
	}
	hover, changed, err := a.installBodies(ctx, bodies, names, add, network)
	if err != nil {
		return 0, err
	}
	if !add {
		if err := a.render(); err != nil {
			return 0, err
		}
	}
	if changed {
		a.notifyHover(hover)
	}
	return len(bodies), nil
}

func (a *app) installBodies(ctx context.Context, bodies []load.Body, names []string, add, network bool) (string, bool, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if network {
		count := len(bodies)
		triangles := 0
		if add {
			count += a.s.NumBodies()
			for _, body := range a.s.Bodies() {
				triangles += body.Source.Report().Triangles
			}
		}
		if count > remote.MaxBodies {
			return "", false, fmt.Errorf("%w: remote scene exceeds the %d body limit", load.ErrLimit, remote.MaxBodies)
		}
		for _, body := range bodies {
			triangles += body.Mesh.Report().Triangles
		}
		if triangles > remote.MaxSceneTriangles {
			return "", false, fmt.Errorf("%w: remote scene exceeds the %d triangle limit", load.ErrLimit, remote.MaxSceneTriangles)
		}
	}
	if add {
		a.resize()
		a.s.SetViewport(a.viewport())
		if err := a.s.AddAndDraw(ctx, bodies, names, a.drawSession); err != nil {
			a.schedule()
			return "", false, err
		}
		hover, changed := a.recordHover()
		return hover, changed, nil
	}
	a.s.SetViewport(a.viewport())
	return "", false, a.s.Load(ctx, bodies, names)
}

// bytesFromJS copies a Uint8Array into Go memory, refusing one longer than limit
// before allocating.
func bytesFromJS(v js.Value, limit int64) ([]byte, error) {
	if !v.InstanceOf(js.Global().Get("Uint8Array")) {
		return nil, fmt.Errorf("load takes a Uint8Array")
	}
	n := v.Get("length").Int()
	if int64(n) > limit {
		return nil, fmt.Errorf("%w: input is larger than %d bytes", load.ErrLimit, limit)
	}
	buf := make([]byte, n)
	js.CopyBytesToGo(buf, v)
	return buf, nil
}

// callback wraps fn so a panic is recovered, counted and logged instead of
// ending the page.
func (a *app) callback(fn func(this js.Value, args []js.Value)) js.Func {
	return js.FuncOf(func(this js.Value, args []js.Value) any {
		if msg := a.g.Do(func() { fn(this, args) }); msg != "" {
			js.Global().Get("console").Call("error", msg)
		}
		return nil
	})
}

// promise runs fn on its own goroutine and returns a promise for its result.
// An error rejects with the error text, and a panic rejects with the panic text
// after the guard counted it.
func (a *app) promise(fn func() (js.Value, error)) js.Value {
	var executor js.Func
	executor = js.FuncOf(func(_ js.Value, args []js.Value) any {
		resolve, reject := args[0], args[1]
		go func() {
			defer executor.Release()
			var result js.Value
			var err error
			msg := a.g.Do(func() { result, err = fn() })
			switch {
			case msg != "":
				reject.Invoke(msg)
			case err != nil:
				reject.Invoke(err.Error())
			default:
				resolve.Invoke(result)
			}
		}()
		return nil
	})
	return js.Global().Get("Promise").New(executor)
}

// loadPromise is the JS-facing load: Uint8Array in, {bodies} out.
func (a *app) loadPromise(args []js.Value, network bool) js.Value {
	return a.promise(func() (js.Value, error) {
		if len(args) < 1 || len(args) > 4 {
			return js.Undefined(), fmt.Errorf("load takes bytes, an optional name, an optional add flag and an optional chord in mm")
		}
		limit := load.DefaultLimits().MaxInputBytes
		if network {
			limit = remote.MaxAssetBytes
		}
		data, err := bytesFromJS(args[0], limit)
		if err != nil {
			return js.Undefined(), err
		}
		name := ""
		if len(args) > 1 && args[1].Type() == js.TypeString {
			name = args[1].String()
		}
		add := len(args) > 2 && args[2].Type() == js.TypeBoolean && args[2].Bool()
		chord := 0.0
		if len(args) > 3 && args[3].Type() == js.TypeNumber {
			chord = args[3].Float()
			if chord == 0 {
				return js.Undefined(), fmt.Errorf("%w: the chord must be between %g and %g mm",
					load.ErrLimit, load.MinChordMM, load.MaxChordMM)
			}
		}
		n, err := a.loadBytes(data, name, add, chord, network)
		if err != nil {
			return js.Undefined(), err
		}
		out := js.Global().Get("Object").New()
		out.Set("bodies", n)
		return out, nil
	})
}

// install registers the page API and the DOM handlers.
func (a *app) install() {
	api := js.Global().Get("Object").New()
	api.Set("load", a.callbackValue(func(_ js.Value, args []js.Value) any { return a.loadPromise(args, false) }))
	api.Set("remoteLoad", a.callbackValue(func(_ js.Value, args []js.Value) any { return a.loadPromise(args, true) }))
	api.Set("remoteState", a.callbackValue(func(js.Value, []js.Value) any { return a.remoteState() }))
	api.Set("remoteCommand", a.callbackValue(func(_ js.Value, args []js.Value) any { return a.remoteCommand(args) }))
	api.Set("run", a.callbackValue(func(_ js.Value, args []js.Value) any { return a.run(args) }))
	api.Set("screenshot", a.callbackValue(func(js.Value, []js.Value) any { return a.screenshot(false) }))
	api.Set("remoteScreenshot", a.callbackValue(func(js.Value, []js.Value) any { return a.screenshot(true) }))
	api.Set("settleSection", a.callbackValue(func(js.Value, []js.Value) any { return a.settleSection() }))
	api.Set("state", a.callbackValue(func(js.Value, []js.Value) any { return a.stateJSON() }))
	api.Set("spacemouse", spacemouseAPI(a))
	js.Global().Set("decadViewer", api)

	opts := js.Global().Get("Object").New()
	opts.Set("passive", false)
	listen := func(target js.Value, name string, fn func(ev js.Value)) {
		target.Call("addEventListener", name, a.callback(func(_ js.Value, args []js.Value) { fn(args[0]) }), opts)
	}
	win := js.Global()
	for name, kind := range map[string]session.PointerKind{
		"pointerdown": session.PointerDown, "pointermove": session.PointerMove,
		"pointerup": session.PointerUp, "pointercancel": session.PointerCancel,
	} {
		listen(a.canvas, name, func(ev js.Value) { a.onPointer(kind, ev) })
	}
	listen(a.canvas, "pointerleave", func(js.Value) {
		a.mu.Lock()
		a.s.PointerLeave()
		a.mu.Unlock()
		a.schedule()
	})
	listen(a.canvas, "wheel", a.onWheel)
	listen(a.canvas, "contextmenu", func(ev js.Value) { ev.Call("preventDefault") })
	listen(win, "keydown", a.onKey)
	listen(win, "resize", func(js.Value) { a.schedule() })
}

// notify tells the page that session state may have changed, by calling
// decadViewer.onchange if the page set it. It must not be called with a.mu held:
// the page reads the state back.
func (a *app) notify() {
	if f := js.Global().Get("decadViewer").Get("onchange"); f.Type() == js.TypeFunction {
		f.Invoke()
	}
}

// run is the JS-facing command bridge: run(name, arg) returns {result} or
// {error}, where result is the command's JSON text.
func (a *app) run(args []js.Value) js.Value {
	out := js.Global().Get("Object").New()
	if len(args) < 1 || args[0].Type() != js.TypeString {
		out.Set("error", "run takes a command name and an optional argument")
		return out
	}
	arg := ""
	if len(args) > 1 && args[1].Type() == js.TypeString {
		arg = args[1].String()
	}
	a.mu.Lock()
	a.s.SetViewport(a.viewport())
	res, err := a.s.Command(args[0].String(), arg)
	a.mu.Unlock()
	a.schedule()
	a.notify()
	if err != nil {
		out.Set("error", err.Error())
		return out
	}
	out.Set("result", res)
	return out
}

// screenshot draws one frame and returns it as {width, height, png} with png a
// Uint8Array, or {error}. The frame is read in the same task it is drawn in, so
// the browser has not yet cleared it.
func (a *app) screenshot(network bool) js.Value {
	out := js.Global().Get("Object").New()
	a.resize()
	if network {
		w, h := a.r.Size()
		if h <= 0 || w <= 0 || w > remote.MaxPixels/h {
			out.Set("error", "remote screenshot exceeds the pixel limit")
			return out
		}
	}
	a.mu.Lock()
	a.s.SetViewport(a.viewport())
	err := a.r.Draw(a.s.Frame())
	w, h, rgba := a.r.Read()
	a.mu.Unlock()
	if err != nil {
		out.Set("error", err.Error())
		return out
	}
	data, err := output.PNG(w, h, rgba)
	if err != nil {
		out.Set("error", err.Error())
		return out
	}
	if network && len(data) > remote.MaxPNGBytes {
		out.Set("error", "remote screenshot exceeds the byte limit")
		return out
	}
	arr := js.Global().Get("Uint8Array").New(len(data))
	js.CopyBytesToJS(arr, data)
	out.Set("width", w)
	out.Set("height", h)
	out.Set("png", arr)
	return out
}

// settleSection reads the section cuts of large bodies that State left waiting,
// draws again when it read any, and reports whether it did.
func (a *app) settleSection() bool {
	a.mu.Lock()
	read, err := a.s.SettleSection(context.Background())
	a.mu.Unlock()
	if err != nil {
		js.Global().Get("console").Call("error", err.Error())
	}
	if read {
		a.schedule()
	}
	return read
}

// stateJSON returns the session snapshot as JSON text.
func (a *app) stateJSON() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	text, err := a.s.StateJSON()
	if err != nil {
		return `{"error":` + fmt.Sprintf("%q", err.Error()) + `}`
	}
	return text
}

// callbackValue is like callback for a function that returns a value to JS.
// A panic returns undefined after the guard counted it.
func (a *app) callbackValue(fn func(this js.Value, args []js.Value) any) js.Func {
	return js.FuncOf(func(this js.Value, args []js.Value) any {
		var out any
		if msg := a.g.Do(func() { out = fn(this, args) }); msg != "" {
			js.Global().Get("console").Call("error", msg)
			return nil
		}
		return out
	})
}

// canvasPoint converts a pointer event's position to framebuffer pixels of the
// canvas, the one coordinate conversion the presentation layer owns: the
// offset from the canvas's CSS box, scaled by the framebuffer to box ratio.
func (a *app) canvasPoint(ev js.Value) (x, y float64) {
	rect := a.canvas.Call("getBoundingClientRect")
	w, h := rect.Get("width").Float(), rect.Get("height").Float()
	if !(w > 0) || !(h > 0) {
		return 0, 0
	}
	sx := float64(a.canvas.Get("width").Int()) / w
	sy := float64(a.canvas.Get("height").Int()) / h
	return (ev.Get("clientX").Float() - rect.Get("left").Float()) * sx,
		(ev.Get("clientY").Float() - rect.Get("top").Float()) * sy
}

func mods(ev js.Value) session.Mods {
	return session.Mods{
		Shift: ev.Get("shiftKey").Bool(), Ctrl: ev.Get("ctrlKey").Bool(),
		Alt: ev.Get("altKey").Bool(), Meta: ev.Get("metaKey").Bool(),
	}
}

func (a *app) onPointer(kind session.PointerKind, ev js.Value) {
	x, y := a.canvasPoint(ev)
	pe := session.PointerEvent{
		Kind: kind, ID: ev.Get("pointerId").Int(), Touch: ev.Get("pointerType").String() == "touch",
		X: x, Y: y, Button: ev.Get("button").Int(), Mods: mods(ev),
	}
	switch kind {
	case session.PointerDown:
		a.canvas.Call("setPointerCapture", ev.Get("pointerId"))
		ev.Call("preventDefault")
	case session.PointerMove, session.PointerUp, session.PointerCancel:
	}
	a.mu.Lock()
	a.s.SetViewport(a.viewport())
	changed := a.s.Pointer(pe)
	a.mu.Unlock()
	if changed {
		a.schedule()
	}
	if kind == session.PointerUp || kind == session.PointerCancel {
		a.notify()
	}
}

func (a *app) onWheel(ev js.Value) {
	x, y := a.canvasPoint(ev)
	we := session.WheelEvent{
		X: x, Y: y, DX: ev.Get("deltaX").Float(), DY: ev.Get("deltaY").Float(),
		Mode: session.WheelMode(ev.Get("deltaMode").Int()), Mods: mods(ev),
	}
	we.PixelScale = a.canvasScale()
	a.mu.Lock()
	a.s.SetViewport(a.viewport())
	a.s.Wheel(we)
	a.mu.Unlock()
	a.schedule()
	ev.Call("preventDefault")
}

// canvasScale returns the framebuffer pixels per CSS pixel of the canvas.
func (a *app) canvasScale() float64 {
	w := a.canvas.Call("getBoundingClientRect").Get("width").Float()
	if !(w > 0) {
		return 1
	}
	return float64(a.canvas.Get("width").Int()) / w
}

// editable reports whether a key event's target takes text input.
func editable(target js.Value) bool {
	if !target.Truthy() {
		return false
	}
	switch target.Get("tagName").String() {
	case "INPUT", "TEXTAREA", "SELECT":
		return true
	}
	return target.Get("isContentEditable").Bool()
}

func (a *app) onKey(ev js.Value) {
	if editable(ev.Get("target")) {
		return
	}
	a.mu.Lock()
	a.s.SetViewport(a.viewport())
	handled := a.s.Key(session.KeyEvent{Key: ev.Get("key").String(), Mods: mods(ev)})
	a.mu.Unlock()
	if handled {
		ev.Call("preventDefault")
		a.schedule()
		a.notify()
	}
}
