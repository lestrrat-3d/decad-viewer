package e2e_test

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

// navCam is the camera the page's save-view reports.
type navCam struct {
	Eye        []float64 `json:"eye"`
	Target     []float64 `json:"target"`
	HalfHeight float64   `json:"halfHeightMM"`
}

func (a *appPage) cam(t *testing.T) navCam {
	t.Helper()
	var c navCam
	a.eval(t, `JSON.parse(decadViewer.run("save-view", "").result).camera`, &c)
	return c
}

func (a *appPage) waitJS(t *testing.T, expr string) {
	t.Helper()
	require.NoError(t, chromedp.Run(a.ctx, chromedp.Poll(expr, nil, chromedp.WithPollingTimeout(10*time.Second))))
}

// send delivers a hand-built report to the page's fake device.
func (a *appPage) send(t *testing.T, id int, bytes ...int) {
	t.Helper()
	var ok bool
	list, err := json.Marshal(bytes)
	require.NoError(t, err)
	a.eval(t, fmt.Sprintf(`fakeHIDSend(%d, %s); true`, id, list), &ok)
}

// axes350 is the report payload for 350 on the first axis and 0 on the others,
// signed little-endian.
var (
	pos350  = []int{0x5e, 0x01, 0, 0, 0, 0} // +350, 0, 0
	neg350y = []int{0, 0, 0xa2, 0xfe, 0, 0} // 0, -350, 0
	zero6   = []int{0, 0, 0, 0, 0, 0}
)

// connectedApp opens the app on the box in the top view with the fake device
// connected and the default settings.
func connectedApp(t *testing.T) *appPage {
	t.Helper()
	a := openApp(t, "box")
	var ok bool
	a.eval(t, `try { localStorage.removeItem("decad-viewer.spacemouse"); } catch (e) {} ; true`, &ok)
	a.eval(t, fakeHID+`; true`, &ok)
	a.click(t, `button[data-arg="top"]`)
	a.click(t, "#sm-connect")
	a.waitText(t, "#sm-state", "Connected")
	return a
}

// TestSpaceMouseNavigation catches device motion that does not reach the
// camera, or does not stop: with the box in the top view (+X right), holding the
// cap right moves the camera target toward -X only (the content goes right),
// pushing it away zooms in, and after a zero report the camera stays put.
func TestSpaceMouseNavigation(t *testing.T) {
	a := connectedApp(t)
	before := a.cam(t)
	a.send(t, 1, pos350...)
	a.waitJS(t, fmt.Sprintf(`JSON.parse(decadViewer.run("save-view", "").result).camera.target[0] < %v - 1`, before.Target[0]))
	a.send(t, 1, zero6...)
	time.Sleep(150 * time.Millisecond)
	still := a.cam(t)
	time.Sleep(150 * time.Millisecond)
	require.Equal(t, still, a.cam(t), "the camera stops with the device")
	require.Less(t, still.Target[0], before.Target[0])
	require.InDelta(t, before.Target[1], still.Target[1], 1e-9*(1+before.Target[1]*before.Target[1]))
	require.Equal(t, before.Target[2], still.Target[2])

	a.send(t, 1, neg350y...)
	a.waitJS(t, fmt.Sprintf(`JSON.parse(decadViewer.run("save-view", "").result).camera.eye[2] < %v - 1`, still.Eye[2]))
	a.send(t, 1, zero6...)
}

// TestSpaceMousePolarOrbit catches the first rotation step snapping the
// screen-right direction away from the heading set by Top or Bottom.
func TestSpaceMousePolarOrbit(t *testing.T) {
	a := openApp(t, "box")
	var ok bool
	a.eval(t, `globalThis.fakeHIDCombined = true; `+fakeHID+`; true`, &ok)
	a.click(t, "#sm-connect")
	a.waitText(t, "#sm-state", "Connected")
	for _, preset := range []string{"top", "bottom"} {
		t.Run(preset, func(t *testing.T) {
			a.click(t, fmt.Sprintf(`button[data-arg="%s"]`, preset))
			var angle float64
			a.eval(t, `new Promise(resolve => {
			  fakeHIDSend(1, [0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x5e, 0x01]);
			  requestAnimationFrame(() => {
			    const { eye, target } = JSON.parse(decadViewer.run("save-view", "").result).camera;
			    fakeHIDSend(1, Array(12).fill(0));
			    // The XY direction of screen right is forward × world +Z.
			    const angle = Math.atan2(eye[0] - target[0], target[1] - eye[1]);
			    requestAnimationFrame(() => resolve(angle));
			  });
			})`, &angle)
			// Both presets start with +X on the right. One nominal 60 Hz
			// step at full deflection rotates that direction by -2/60 rad.
			require.InDelta(t, -2.0/60, angle, 1e-10)
		})
	}
}

// TestSpaceMouseLocksAndSettings catches a locked motion still moving the camera
// and settings that are not kept: with Pan unchecked a full push right leaves
// the target where it was, and the unchecked state is in local storage.
func TestSpaceMouseLocksAndSettings(t *testing.T) {
	a := connectedApp(t)
	a.click(t, "#sm-pan")
	before := a.cam(t)
	a.send(t, 1, pos350...)
	time.Sleep(300 * time.Millisecond)
	a.send(t, 1, zero6...)
	require.Equal(t, before.Target, a.cam(t).Target)
	var stored string
	a.eval(t, `localStorage.getItem("decad-viewer.spacemouse")`, &stored)
	require.Contains(t, stored, `"pan":false`)

	a.click(t, "#sm-enabled")
	a.click(t, "#sm-pan")
	a.send(t, 1, pos350...)
	time.Sleep(300 * time.Millisecond)
	a.send(t, 1, zero6...)
	require.Equal(t, before.Target, a.cam(t).Target, "off means off")
}

// TestSpaceMouseButtons catches buttons that do not run their view: the default
// second button shows the iso view (the eye leaves the vertical line over the
// target), a button learned for Front shows the front view, and holding a button
// does not run it again.
func TestSpaceMouseButtons(t *testing.T) {
	a := connectedApp(t)
	top := a.cam(t)
	require.Equal(t, top.Target[0], top.Eye[0])
	a.send(t, 3, 0x02, 0x00)
	a.waitJS(t, `JSON.parse(decadViewer.run("save-view", "").result).camera.eye[0] !== JSON.parse(decadViewer.run("save-view", "").result).camera.target[0]`)
	a.send(t, 3, 0x00, 0x00)

	require.NoError(t, chromedp.Run(a.ctx, chromedp.SetValue("#sm-action", "view front", chromedp.ByID)))
	a.click(t, "#sm-learn")
	a.send(t, 3, 0x20, 0x00) // button 5
	a.waitText(t, "#sm-buttons", "Button 5: view front")
	a.send(t, 3, 0x00, 0x00)
	a.send(t, 3, 0x20, 0x00)
	// Front looks along +Y: the eye is at smaller y than the target.
	a.waitJS(t, `(() => { const c = JSON.parse(decadViewer.run("save-view", "").result).camera; return c.eye[1] < c.target[1] - 1; })()`)
}

// TestSpaceMouseZoomKeepsCentre catches a zoom push that also carries some lift
// moving the camera target off the model.
func TestSpaceMouseZoomKeepsCentre(t *testing.T) {
	a := connectedApp(t)
	before := a.cam(t)
	// Tx 0, Ty -300 (pushed away), Tz -100 (lifted).
	a.send(t, 1, 0, 0, 0xd4, 0xfe, 0x9c, 0xff)
	// In the top view the eye is straight above the target.
	a.waitJS(t, fmt.Sprintf(`JSON.parse(decadViewer.run("save-view", "").result).camera.eye[2] < %v`,
		before.Target[2]+(before.Eye[2]-before.Target[2])*0.8))
	a.send(t, 1, zero6...)
	require.Equal(t, before.Target, a.cam(t).Target)
}
