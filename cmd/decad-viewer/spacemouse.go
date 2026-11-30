//go:build js && wasm

package main

import (
	"errors"
	"fmt"
	"syscall/js"

	"github.com/lestrrat-3d/decad-viewer/internal/spacemouse"
)

// maxReportBytes bounds the payload copied from JS for one report. HID input
// reports are far smaller.
const maxReportBytes = 1024

// spacemouseAPI is decadViewer.spacemouse: the Go side of the page's SpaceMouse
// block. The page owns WebHID; Go decodes what it reads.
//
//	describe(reportId, Uint8Array) -> one line of text for the diagnostic log
//	product(vendorId, productId)   -> the model name, or a note that it is unlisted
func spacemouseAPI(a *app) js.Value {
	api := js.Global().Get("Object").New()
	api.Set("describe", a.callbackValue(func(_ js.Value, args []js.Value) any {
		if len(args) != 2 || args[0].Type() != js.TypeNumber {
			return "describe takes a report id and a Uint8Array"
		}
		data, err := bytesFromJS(args[1], maxReportBytes)
		if err != nil {
			return err.Error()
		}
		r, err := spacemouse.Decode(uint8(args[0].Int()&0xff), data)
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
