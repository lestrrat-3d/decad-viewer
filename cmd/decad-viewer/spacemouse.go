//go:build js && wasm

package main

import (
	"errors"
	"fmt"
	"syscall/js"

	"github.com/lestrrat-3d/decad-viewer/internal/session"
	"github.com/lestrrat-3d/decad-viewer/internal/spacemouse"
)

// maxReportBytes bounds the payload copied from JS for one report. HID input
// reports are far smaller.
const maxReportBytes = 1024

// firstStepSeconds is the frame time assumed for the first step of a motion,
// when no earlier frame time exists.
const firstStepSeconds = 1.0 / 60

// spaceMouse is the navigation state behind decadViewer.spacemouse. The
// navigator and the learn request change only under app.mu. The tick runs on
// animation frames while an axis is held past the dead zone.
type spaceMouse struct {
	a       *app
	nav     *spacemouse.Navigator
	learn   string
	ticking bool
	last    float64
	tick    js.Func
}

// onTick applies one step of motion for the frame at ts (milliseconds) and asks
// for the next frame while the device is still deflected.
func (sm *spaceMouse) onTick(ts float64) {
	sm.a.mu.Lock()
	dt := firstStepSeconds
	if sm.last > 0 {
		dt = (ts - sm.last) / 1000
	}
	sm.last = ts
	m := sm.nav.Motion(dt)
	active := sm.nav.Active()
	sm.a.s.SetViewport(sm.a.viewport())
	changed := sm.a.s.Navigate(session.Navigation{
		Azimuth: m.Azimuth, Elevation: m.Elevation, PanX: m.PanX, PanY: m.PanY, Zoom: m.Zoom,
	})
	sm.ticking = active
	sm.a.mu.Unlock()
	if changed {
		sm.a.schedule()
	}
	if active {
		js.Global().Call("requestAnimationFrame", sm.tick)
		return
	}
	sm.last = 0
	sm.a.notify()
}

// report takes one input report. It returns the diagnostic line.
func (sm *spaceMouse) report(id uint8, data []byte, combined bool) string {
	r, err := spacemouse.DecodeWithLayout(id, data, combined)
	switch {
	case errors.Is(err, spacemouse.ErrUnknown):
		return "layout unknown"
	case err != nil:
		return err.Error()
	}
	sm.a.mu.Lock()
	pressed := sm.nav.Apply(r)
	ran := false
	for _, b := range pressed {
		if sm.learn != "" {
			// The request was validated when it was made.
			_ = sm.nav.Buttons().Assign(b, sm.learn)
			sm.learn = ""
			break
		}
		action, ok := sm.nav.Buttons().Action(b)
		if !ok || !sm.nav.Config().Enabled {
			continue
		}
		name, arg, err := spacemouse.ParseAction(action)
		if err != nil {
			continue
		}
		sm.a.s.SetViewport(sm.a.viewport())
		if _, err := sm.a.s.Command(name, arg); err == nil {
			ran = true
		}
	}
	start := sm.nav.Active() && !sm.ticking
	if start {
		sm.ticking = true
	}
	sm.a.mu.Unlock()
	if ran {
		sm.a.schedule()
		sm.a.notify()
	}
	if start {
		js.Global().Call("requestAnimationFrame", sm.tick)
	}
	return r.String()
}

// errText is the text a JS caller gets for an error, or the empty string.
func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// spacemouseAPI is decadViewer.spacemouse: the Go side of the page's SpaceMouse
// block. The page owns WebHID; Go decodes what it reads and moves the camera.
//
//	describe(reportId, Uint8Array, combined?) -> one line of text for the diagnostic log, no effect
//	report(reportId, Uint8Array, combined?)   -> the same line; the report also drives the camera and buttons
//	product(vendorId, productId)   -> the model name, or a note that it is unlisted
//	vendorIds()                    -> the vendor ids to ask the browser for
//	settings() / setSettings(text) -> the settings as JSON; set returns "" or the error
//	assign(button, action), clearButton(button), actions()
//	learn(action) -> "" or the error; the next button pressed gets the action; learning() says it is waiting
//	reset()        -> forget the device state, as when it went away
func spacemouseAPI(a *app) js.Value {
	sm := new(spaceMouse)
	sm.a = a
	sm.nav = spacemouse.NewNavigator()
	sm.tick = a.callback(func(_ js.Value, args []js.Value) { sm.onTick(args[0].Float()) })
	api := js.Global().Get("Object").New()
	api.Set("report", a.callbackValue(func(_ js.Value, args []js.Value) any {
		if len(args) < 2 || len(args) > 3 || args[0].Type() != js.TypeNumber {
			return "report takes a report id, a Uint8Array, and an optional combined flag"
		}
		data, err := bytesFromJS(args[1], maxReportBytes)
		if err != nil {
			return err.Error()
		}
		return sm.report(uint8(args[0].Int()&0xff), data, len(args) == 3 && args[2].Equal(js.ValueOf(true)))
	}))
	api.Set("settings", a.callbackValue(func(js.Value, []js.Value) any {
		a.mu.Lock()
		defer a.mu.Unlock()
		text, err := sm.nav.MarshalSettings()
		if err != nil {
			return err.Error()
		}
		return string(text)
	}))
	api.Set("setSettings", a.callbackValue(func(_ js.Value, args []js.Value) any {
		if len(args) != 1 || args[0].Type() != js.TypeString {
			return "setSettings takes the settings text"
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		return errText(sm.nav.LoadSettings([]byte(args[0].String())))
	}))
	api.Set("assign", a.callbackValue(func(_ js.Value, args []js.Value) any {
		if len(args) != 2 || args[0].Type() != js.TypeNumber || args[1].Type() != js.TypeString {
			return "assign takes a button number and an action"
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		return errText(sm.nav.Buttons().Assign(args[0].Int(), args[1].String()))
	}))
	api.Set("clearButton", a.callbackValue(func(_ js.Value, args []js.Value) any {
		if len(args) != 1 || args[0].Type() != js.TypeNumber {
			return "clearButton takes a button number"
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		sm.nav.Buttons().Clear(args[0].Int())
		return ""
	}))
	api.Set("learn", a.callbackValue(func(_ js.Value, args []js.Value) any {
		if len(args) != 1 || args[0].Type() != js.TypeString {
			return "learn takes an action, or an empty string to stop"
		}
		a.mu.Lock()
		defer a.mu.Unlock()
		if args[0].String() == "" {
			sm.learn = ""
			return ""
		}
		if _, _, err := spacemouse.ParseAction(args[0].String()); err != nil {
			return err.Error()
		}
		sm.learn = args[0].String()
		return ""
	}))
	api.Set("learning", a.callbackValue(func(js.Value, []js.Value) any {
		a.mu.Lock()
		defer a.mu.Unlock()
		return sm.learn != ""
	}))
	api.Set("reset", a.callbackValue(func(js.Value, []js.Value) any {
		a.mu.Lock()
		defer a.mu.Unlock()
		sm.nav.Reset()
		return nil
	}))
	api.Set("actions", a.callbackValue(func(js.Value, []js.Value) any {
		acts := spacemouse.Actions()
		out := js.Global().Get("Array").New(len(acts))
		for i, x := range acts {
			out.SetIndex(i, x)
		}
		return out
	}))
	api.Set("describe", a.callbackValue(func(_ js.Value, args []js.Value) any {
		if len(args) < 2 || len(args) > 3 || args[0].Type() != js.TypeNumber {
			return "describe takes a report id, a Uint8Array, and an optional combined flag"
		}
		data, err := bytesFromJS(args[1], maxReportBytes)
		if err != nil {
			return err.Error()
		}
		r, err := spacemouse.DecodeWithLayout(uint8(args[0].Int()&0xff), data, len(args) == 3 && args[2].Equal(js.ValueOf(true)))
		switch {
		case errors.Is(err, spacemouse.ErrUnknown):
			return "layout unknown"
		case err != nil:
			return err.Error()
		}
		return r.String()
	}))
	api.Set("product", a.callbackValue(func(_ js.Value, args []js.Value) any {
		if len(args) != 2 || args[0].Type() != js.TypeNumber || args[1].Type() != js.TypeNumber {
			return "product takes a vendor id and a product id"
		}
		vid, pid := uint16(args[0].Int()&0xffff), uint16(args[1].Int()&0xffff)
		p, ok := spacemouse.Lookup(vid, pid)
		if !ok {
			return "not in the model table"
		}
		if p.Buttons == 0 {
			return p.Name
		}
		return fmt.Sprintf("%s, %d buttons", p.Name, p.Buttons)
	}))
	api.Set("vendorIds", a.callbackValue(func(js.Value, []js.Value) any {
		ids := spacemouse.VendorIDs()
		out := js.Global().Get("Array").New(len(ids))
		for i, id := range ids {
			out.SetIndex(i, int(id))
		}
		return out
	}))
	return api
}
