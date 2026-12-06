//go:build js && wasm && e2e

package main

import (
	"encoding/json"
	"fmt"
	"math"
	"syscall/js"

	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/r3"
)

// e2eBuild is true under the e2e tag: the drawing buffer is kept so tests can
// read pixels back.
const e2eBuild = true

// viewJSON is the argument of setView.
type viewJSON struct {
	Projection   string     `json:"projection"`
	Eye          [3]float64 `json:"eye"`
	Target       [3]float64 `json:"target"`
	Up           [3]float64 `json:"up"`
	HalfHeightMM float64    `json:"halfHeightMM"`
	FovYDeg      float64    `json:"fovYDeg"`
}

func vec(v [3]float64) r3.Vec { return r3.Vec{X: v[0], Y: v[1], Z: v[2]} }

// setView replaces the camera; the clip distances follow the loaded bounds.
func (a *app) setView(text string) error {
	var v viewJSON
	if err := json.Unmarshal([]byte(text), &v); err != nil {
		return err
	}
	cam := scene.Camera{
		Projection: scene.Perspective, Eye: vec(v.Eye), Target: vec(v.Target), Up: vec(v.Up),
		HalfHeight: v.HalfHeightMM, FovY: v.FovYDeg * math.Pi / 180, Near: 0, Far: 0,
	}
	switch v.Projection {
	case "ortho":
		cam.Projection = scene.Orthographic
	case "persp":
	default:
		return fmt.Errorf("unknown projection %q", v.Projection)
	}
	a.mu.Lock()
	a.s.SetCamera(cam)
	a.mu.Unlock()
	return nil
}

// getView returns the camera in the shape setView takes.
func (a *app) getView() string {
	a.mu.Lock()
	c := a.s.Camera()
	a.mu.Unlock()
	v := viewJSON{
		Projection: "persp", Eye: [3]float64{c.Eye.X, c.Eye.Y, c.Eye.Z},
		Target: [3]float64{c.Target.X, c.Target.Y, c.Target.Z}, Up: [3]float64{c.Up.X, c.Up.Y, c.Up.Z},
		HalfHeightMM: c.HalfHeight, FovYDeg: c.FovY * 180 / math.Pi,
	}
	if c.Projection == scene.Orthographic {
		v.Projection = "ortho"
	}
	text, _ := json.Marshal(v)
	return string(text)
}

// registerTestHook installs globalThis.decadViewerTest. Functions that can fail
// return the error text, or "" on success.
func registerTestHook(a *app) {
	hook := js.Global().Get("Object").New()
	hook.Set("load", a.callbackValue(func(_ js.Value, args []js.Value) any { return a.loadPromise(args, false) }))
	hook.Set("setView", a.callbackValue(func(_ js.Value, args []js.Value) any {
		if err := a.setView(args[0].String()); err != nil {
			return err.Error()
		}
		return ""
	}))
	hook.Set("getView", a.callbackValue(func(js.Value, []js.Value) any { return a.getView() }))
	hook.Set("render", a.callbackValue(func(js.Value, []js.Value) any {
		if err := a.render(); err != nil {
			return err.Error()
		}
		return ""
	}))
	hook.Set("pixels", a.callbackValue(func(js.Value, []js.Value) any { return a.r.Pixels() }))
	hook.Set("lastPick", a.callbackValue(func(js.Value, []js.Value) any { return a.lastPick() }))
	hook.Set("panics", a.callbackValue(func(js.Value, []js.Value) any { return int(a.g.Panics()) }))
	hook.Set("rendererInfo", a.callbackValue(func(js.Value, []js.Value) any { return a.r.Info() }))
	// crash makes a promise callback panic, to show that the guard rejects the
	// promise, counts the panic and leaves the page alive.
	hook.Set("crash", a.callbackValue(func(js.Value, []js.Value) any {
		return a.promise(func() (js.Value, error) {
			panic("injected test panic")
		})
	}))
	js.Global().Set("decadViewerTest", hook)
}

// lastPick returns the surface the last click met as {body, triangle, kind,
// index, point}, where kind and index say what the click selected, or null
// when it met nothing.
func (a *app) lastPick() any {
	a.mu.Lock()
	defer a.mu.Unlock()
	p, ok := a.s.LastPick()
	if !ok {
		return nil
	}
	out := js.Global().Get("Object").New()
	out.Set("body", p.Body)
	out.Set("triangle", p.Triangle)
	out.Set("kind", p.Selected.Kind.String())
	out.Set("index", p.Selected.Index)
	out.Set("point", js.Global().Get("Array").New(p.Point.X, p.Point.Y, p.Point.Z))
	return out
}
