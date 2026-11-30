//go:build js && wasm

package main

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"sync"
	"syscall/js"

	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/meshprep"
	"github.com/lestrrat-3d/decad-viewer/internal/present/guard"
	"github.com/lestrrat-3d/decad-viewer/internal/present/webgl"
	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/r3"
)

// app is the viewer's state. The scene, builder and body count change only
// under mu; DOM handlers and the load goroutine both take it.
type app struct {
	g      guard.Guard
	canvas js.Value
	r      *webgl.Renderer

	mu      sync.Mutex
	sc      scene.Scene
	builder *drawlist.Builder
	bodies  int

	// Pointer state, touched only by DOM handlers on the event loop.
	dragging bool
	panning  bool
	lastX    float64
	lastY    float64

	frame        js.Func
	framePending bool
}

func newApp(canvas js.Value) (*app, error) {
	r, err := webgl.New(canvas, e2eBuild)
	if err != nil {
		return nil, err
	}
	a := new(app)
	a.canvas = canvas
	a.r = r
	a.sc = scene.Fit(unitBounds(), 1, scene.Perspective)
	a.builder = drawlist.NewBuilder(nil)
	a.frame = js.FuncOf(func(js.Value, []js.Value) any {
		a.framePending = false
		if msg := a.g.Do(func() {
			if err := a.render(); err != nil {
				js.Global().Get("console").Call("error", err.Error())
			}
		}); msg != "" {
			js.Global().Get("console").Call("error", msg)
		}
		return nil
	})
	return a, nil
}

func unitBounds() scene.Bounds {
	return scene.Bounds{Min: r3.Vec{X: -0.5, Y: -0.5, Z: -0.5}, Max: r3.Vec{X: 0.5, Y: 0.5, Z: 0.5}}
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
	defer a.mu.Unlock()
	return a.r.Draw(a.builder.Build(a.sc.Camera, a.viewport()))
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
// scene. A failure leaves the previous scene and camera untouched.
func (a *app) loadBytes(data []byte) (int, error) {
	ctx := context.Background()
	bodies, err := load.Decode(ctx, bytes.NewReader(data), load.DefaultLimits())
	if err != nil {
		return 0, err
	}
	items := make([]drawlist.Item, 0, len(bodies))
	var bounds scene.Bounds
	for i, b := range bodies {
		mesh, err := meshprep.Prepare(ctx, b.Mesh, meshprep.DefaultOptions())
		if err != nil {
			return 0, err
		}
		items = append(items, drawlist.Item{Mesh: mesh, Sheet: b.Sheet})
		box := scene.Bounds{Min: mesh.Min, Max: mesh.Max}
		if i == 0 {
			bounds = box
		} else {
			bounds = bounds.Union(box)
		}
	}

	a.mu.Lock()
	a.sc = scene.Fit(bounds, a.viewport().Aspect(), scene.Perspective)
	a.builder = drawlist.NewBuilder(items)
	a.bodies = len(items)
	a.mu.Unlock()
	if err := a.render(); err != nil {
		return 0, err
	}
	return len(items), nil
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
func (a *app) loadPromise(args []js.Value) js.Value {
	return a.promise(func() (js.Value, error) {
		if len(args) != 1 {
			return js.Undefined(), fmt.Errorf("load takes one argument")
		}
		data, err := bytesFromJS(args[0], load.DefaultLimits().MaxInputBytes)
		if err != nil {
			return js.Undefined(), err
		}
		n, err := a.loadBytes(data)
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
	api.Set("load", a.callbackValue(func(_ js.Value, args []js.Value) any { return a.loadPromise(args) }))
	js.Global().Set("decadViewer", api)

	opts := js.Global().Get("Object").New()
	opts.Set("passive", false)
	listen := func(target js.Value, name string, fn func(ev js.Value)) {
		target.Call("addEventListener", name, a.callback(func(_ js.Value, args []js.Value) { fn(args[0]) }), opts)
	}
	win := js.Global()
	listen(a.canvas, "pointerdown", a.onPointerDown)
	listen(a.canvas, "pointermove", a.onPointerMove)
	listen(a.canvas, "pointerup", a.onPointerUp)
	listen(a.canvas, "pointercancel", a.onPointerUp)
	listen(a.canvas, "wheel", a.onWheel)
	listen(a.canvas, "contextmenu", func(ev js.Value) { ev.Call("preventDefault") })
	listen(win, "resize", func(js.Value) { a.schedule() })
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

// framebufferPoint converts a pointer event's CSS position to framebuffer
// pixels: the one coordinate conversion the presentation layer owns.
func framebufferPoint(ev js.Value) (x, y float64) {
	ratio := dpr()
	return ev.Get("clientX").Float() * ratio, ev.Get("clientY").Float() * ratio
}

func (a *app) onPointerDown(ev js.Value) {
	a.dragging = true
	// Shift, or any button but the primary one, pans.
	a.panning = ev.Get("shiftKey").Bool() || ev.Get("button").Int() != 0
	a.lastX, a.lastY = framebufferPoint(ev)
	a.canvas.Call("setPointerCapture", ev.Get("pointerId"))
	ev.Call("preventDefault")
}

func (a *app) onPointerMove(ev js.Value) {
	if !a.dragging {
		return
	}
	x, y := framebufferPoint(ev)
	kind := scene.EventOrbit
	if a.panning {
		kind = scene.EventPan
	}
	a.apply(scene.Event{Kind: kind, DX: x - a.lastX, DY: y - a.lastY})
	a.lastX, a.lastY = x, y
}

func (a *app) onPointerUp(js.Value) { a.dragging = false }

func (a *app) onWheel(ev js.Value) {
	delta := ev.Get("deltaY").Float()
	// deltaMode 1 counts lines and 2 counts pages; convert both to pixels.
	switch ev.Get("deltaMode").Int() {
	case 1:
		delta *= lineHeightPx
	case 2:
		delta *= pageHeightPx
	}
	a.apply(scene.Event{Kind: scene.EventZoom, DX: 0, DY: delta})
	ev.Call("preventDefault")
}

const (
	lineHeightPx = 16
	pageHeightPx = 800
)

func (a *app) apply(ev scene.Event) {
	a.mu.Lock()
	a.sc.Apply(ev, a.viewport())
	a.mu.Unlock()
	a.schedule()
}
