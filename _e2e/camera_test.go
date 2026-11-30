package e2e_test

import (
	"context"
	"encoding/json"
	"math"
	"testing"

	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

// getView reads the camera back from the page.
func (v *viewer) getView(t *testing.T) view {
	t.Helper()
	var text string
	require.NoError(t, chromedp.Run(v.ctx, chromedp.Evaluate(`decadViewerTest.getView()`, &text)))
	var vw view
	require.NoError(t, json.Unmarshal([]byte(text), &vw))
	return vw
}

// mouse sends a mouse event through the browser's input pipeline.
func (v *viewer) mouse(t *testing.T, typ input.MouseType, x, y float64, mod func(*input.DispatchMouseEventParams)) {
	t.Helper()
	require.NoError(t, chromedp.Run(v.ctx, chromedp.ActionFunc(func(ctx context.Context) error {
		p := input.DispatchMouseEvent(typ, x, y)
		if mod != nil {
			mod(p)
		}
		return p.Do(ctx)
	})))
}

func leftButton(p *input.DispatchMouseEventParams) {
	p.Button, p.Buttons, p.ClickCount = input.Left, 1, 1
}

// azimuth returns the angle of the eye about +Z, seen from the target.
func azimuth(vw view) float64 {
	return math.Atan2(vw.Eye[1]-vw.Target[1], vw.Eye[0]-vw.Target[0])
}

// TestViewerMouseOrbit catches a drag lost between the DOM and the camera: a
// real mouse drag of 64 px to the right turns the eye by -64/256 rad about +Z,
// and the frame after it differs from the one before.
func TestViewerMouseOrbit(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "box"))
	before := v.draw(t, frontView(boxCentre))
	startView := v.getView(t)

	v.mouse(t, input.MousePressed, 100, 100, leftButton)
	v.mouse(t, input.MouseMoved, 164, 100, leftButton)
	v.mouse(t, input.MouseReleased, 164, 100, leftButton)

	got := v.getView(t)
	require.InDelta(t, azimuth(startView)-64.0/256, azimuth(got), 1e-9)
	require.InDelta(t, 0, got.Target[0]-startView.Target[0], 1e-12)
	after := v.draw(t, got)
	require.NotEqual(t, before.RGBA, after.RGBA)
	v.requireNoPanics(t)
}

// wheelAt sends a wheel event at a CSS point.
func (v *viewer) wheelAt(t *testing.T, x, y, dy float64, mod func(*input.DispatchMouseEventParams)) {
	t.Helper()
	v.mouse(t, input.MouseWheel, x, y, func(p *input.DispatchMouseEventParams) {
		p.DeltaY = dy
		if mod != nil {
			mod(p)
		}
	})
}

// expectedZoomTarget returns the target and half height an orthographic front
// view should have after the wheel zooms about the CSS pixel (x, y) of a
// square frame, worked from the formulas in agent-docs/design.md: the point of
// the target plane under the cursor stays under it. Front view: right is +X, up
// is +Z.
func expectedZoomTarget(vw view, x, y, factor float64) ([3]float64, float64) {
	nx := x/frameSize*2 - 1
	ny := 1 - y/frameSize*2
	h := vw.HalfHeightMM
	h2 := h * factor
	d := h - h2
	return [3]float64{vw.Target[0] + nx*d, vw.Target[1], vw.Target[2] + ny*d}, h2
}

// TestViewerWheelZoomToCursor catches a wheel that zooms about the centre, and
// CSS against framebuffer pixel mistakes in the cursor position: at device
// pixel ratios 1 and 2 a wheel notch at an off-centre point leaves the world
// point under the cursor in place.
func TestViewerWheelZoomToCursor(t *testing.T) {
	for _, scale := range []float64{1, 2} {
		v := openViewer(t)
		_, _ = v.load(t, corpus(t, "box"))
		require.NoError(t, chromedp.Run(v.ctx, chromedp.EmulateViewport(frameSize, frameSize, chromedp.EmulateScale(scale))))
		start := frontView(boxCentre)
		v.draw(t, start)

		// CDP wheel deltas are device pixels; the page sees CSS pixels, so a
		// notch of 100 CSS px is 100*scale here.
		v.wheelAt(t, 192, 64, -100*scale, nil)
		got := v.getView(t)
		wantTarget, wantHalf := expectedZoomTarget(start, 192, 64, math.Exp2(-100.0/256))
		require.InDelta(t, wantHalf, got.HalfHeightMM, 1e-9, "scale %v", scale)
		for i := range wantTarget {
			require.InDelta(t, wantTarget[i], got.Target[i], 1e-9, "axis %d scale %v", i, scale)
		}
		v.requireNoPanics(t)
	}
}

// touch sends a touch event with the given points; none ends all touches.
func (v *viewer) touch(t *testing.T, typ input.TouchType, points ...[2]float64) {
	t.Helper()
	pts := make([]*input.TouchPoint, len(points))
	for i, p := range points {
		pts[i] = &input.TouchPoint{
			X: p[0], Y: p[1], RadiusX: 1, RadiusY: 1, RotationAngle: 0, Force: 1,
			TangentialPressure: 0, TiltX: 0, TiltY: 0, Twist: 0, ID: float64(i + 1),
		}
	}
	require.NoError(t, chromedp.Run(v.ctx, chromedp.ActionFunc(func(ctx context.Context) error {
		return input.DispatchTouchEvent(typ, pts).Do(ctx)
	})))
}

// TestViewerTouchPinch catches touch input that never reaches the gesture
// code: two fingers moving from 56 px to 112 px apart halve the visible extent
// and keep the midpoint's world point under the midpoint.
func TestViewerTouchPinch(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "box"))
	require.NoError(t, chromedp.Run(v.ctx, emulation.SetTouchEmulationEnabled(true)))
	start := frontView(boxCentre)
	v.draw(t, start)

	v.touch(t, input.TouchStart, [2]float64{100, 128}, [2]float64{156, 128})
	v.touch(t, input.TouchMove, [2]float64{72, 128}, [2]float64{184, 128})
	v.touch(t, input.TouchEnd)

	got := v.getView(t)
	require.InDelta(t, start.HalfHeightMM/2, got.HalfHeightMM, 1e-9)
	// The midpoint (128, 128) is the frame centre, so the target does not move.
	for i := range got.Target {
		require.InDelta(t, start.Target[i], got.Target[i], 1e-9, "axis %d", i)
	}
	v.requireNoPanics(t)
}

// pressKey sends one key to the page.
func (v *viewer) pressKey(t *testing.T, key string) {
	t.Helper()
	require.NoError(t, chromedp.Run(v.ctx, chromedp.KeyEvent(key)))
}

// TestViewerKeyboardPresets catches shortcuts that do not reach the session or
// views that render wrongly: key 5 shows the top view, whose centre pixel is
// the box's top face with view-space normal +Z; key 1 then shows the front.
func TestViewerKeyboardPresets(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "box"))
	v.pressKey(t, "5")
	got := v.getView(t)
	require.InDelta(t, 0, got.Eye[0]-got.Target[0], 1e-9)
	require.InDelta(t, 0, got.Eye[1]-got.Target[1], 1e-9)
	require.Greater(t, got.Eye[2]-got.Target[2], 1.0)

	var failed string
	require.NoError(t, chromedp.Run(v.ctx, chromedp.Evaluate(`decadViewerTest.render()`, &failed)))
	require.Empty(t, failed)
	f := v.pixels(t)
	near(t, lambert(solid, [3]float64{0, 0, 1}), f.at(frameSize/2, frameSize/2), "top face centre")

	v.pressKey(t, "1")
	got = v.getView(t)
	require.InDelta(t, 0, got.Eye[0]-got.Target[0], 1e-9)
	require.Less(t, got.Eye[1]-got.Target[1], -1.0)
	require.InDelta(t, 0, got.Eye[2]-got.Target[2], 1e-9)
	v.requireNoPanics(t)
}
