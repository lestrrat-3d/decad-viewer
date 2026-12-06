package e2e_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

// fakeHID replaces navigator.hid with one device that opens, lists a collection
// and lets the test deliver input reports, so the page's SpaceMouse block runs
// without hardware. The reports are the oracle: bytes written by hand.
const fakeHID = `(() => {
  const dev = new EventTarget();
  const combined = globalThis.fakeHIDCombined;
  Object.assign(dev, {
    vendorId: 0x256f, productId: combined ? 0xc652 : 0xc632,
    productName: combined ? "3Dconnexion Universal Receiver" : "SpaceMouse Pro Wireless", opened: false,
    collections: [{ usagePage: 1, usage: globalThis.fakeHIDUsage ?? 8,
      type: 1, children: [], outputReports: [], featureReports: [],
      inputReports: [{ reportId: 1, items: [{ usagePage: 1, reportSize: 16, reportCount: combined ? 6 : 3,
        usages: (combined ? [48, 49, 50, 51, 52, 53] : [48, 49, 50]).map(u => 0x10000 + u),
        logicalMinimum: -350, logicalMaximum: 350, isRelative: true, isArray: false, hasNull: false }] }] }],
    open: async () => { dev.opened = true; },
    close: async () => { dev.opened = false; },
  });
  const hid = new EventTarget();
  hid.getDevices = async () => (globalThis.fakeHIDPaired ? [dev] : []);
  hid.requestDevice = async () => {
    if (globalThis.fakeHIDDeny) throw new DOMException("refused", globalThis.fakeHIDDeny);
    globalThis.fakeHIDPaired = true;
    return [dev];
  };
  Object.defineProperty(navigator, "hid", { value: hid, configurable: true });
  globalThis.fakeHIDSend = (id, bytes) => {
    const ev = new Event("inputreport");
    ev.reportId = id;
    ev.data = new DataView(new Uint8Array(bytes).buffer);
    dev.dispatchEvent(ev);
  };
  globalThis.fakeHIDUnplug = () => { const ev = new Event("disconnect"); ev.device = dev; hid.dispatchEvent(ev); };
})()`

func (a *appPage) waitText(t *testing.T, sel, want string) {
	t.Helper()
	require.NoError(t, chromedp.Run(a.ctx, chromedp.Poll(
		`document.querySelector(`+jsString(sel)+`).textContent.includes(`+jsString(want)+`)`, nil,
		chromedp.WithPollingTimeout(10*time.Second))))
}

func jsString(s string) string { return `"` + s + `"` }

// TestSpaceMouseDiagnostics catches a diagnostic block that does not show what
// the device sends: after Connect the state says connected, a translation
// report of (1, -1, 350) is logged with its bytes and decoded by the Go side, a
// button report is decoded, the descriptor lists the report id, and the summary
// counts reports per id.
func TestSpaceMouseDiagnostics(t *testing.T) {
	a := openApp(t)
	var ok bool
	a.eval(t, fakeHID+`; true`, &ok)
	a.click(t, "#sm-connect")
	a.waitText(t, "#sm-state", "Connected, waiting for data")
	a.eval(t, `fakeHIDSend(1, [1, 0, 255, 255, 94, 1, 120, 0, 0, 0, 0, 0]); fakeHIDSend(3, [5, 0]); true`, &ok)
	a.waitText(t, "#sm-state", "receiving data")
	a.waitText(t, "#sm-log", "id=1 len=12 01 00")
	a.waitText(t, "#sm-log", "5e 01")
	a.waitText(t, "#sm-log", "translation x=1 y=-1 z=350")
	a.waitText(t, "#sm-log", "id=3 len=2 05 00  buttons 0x5")
	a.waitText(t, "#sm-summary", "2 reports  (id 1: 1  id 3: 1)")
	require.Contains(t, a.text(t, "#sm-descriptor-text"), `"reportId": 1`)
	require.Contains(t, a.text(t, "#sm-devices"), "SpaceMouse Pro Wireless (receiver), 15 buttons")
}

// TestSpaceMouseCombinedMotion catches a combined report dropping rotation or pan.
func TestSpaceMouseCombinedMotion(t *testing.T) {
	a := openApp(t, "box")
	var ok bool
	a.eval(t, `globalThis.fakeHIDCombined = true; `+fakeHID+`; true`, &ok)
	a.click(t, `button[data-arg="front"]`)
	a.click(t, "#sm-connect")
	a.waitText(t, "#sm-state", "Connected")
	a.waitText(t, "#sm-devices", "model table: 3Dconnexion Universal Receiver")
	before := a.cam(t)
	a.send(t, 1, 0x5e, 0x01, 0, 0, 0, 0, 0xa2, 0xfe, 0, 0, 0, 0)
	a.waitText(t, "#sm-log", "translation x=350 y=0 z=0 rotation rx=-350 ry=0 rz=0")
	a.waitJS(t, fmt.Sprintf(`(() => {
	  const c = JSON.parse(decadViewer.run("save-view", "").result).camera;
	  return c.target[0] < %v - 1 && Math.abs(c.eye[2] - c.target[2] - (%v)) > 1;
	})()`, before.Target[0], before.Eye[2]-before.Target[2]))
	a.send(t, 1, make([]int, 12)...)
}

// TestSpaceMouseReopensGrantedDevice catches a page that lists a granted
// device but waits for another chooser interaction before reading reports.
func TestSpaceMouseReopensGrantedDevice(t *testing.T) {
	installHID := chromedp.ActionFunc(func(ctx context.Context) error {
		_, err := page.AddScriptToEvaluateOnNewDocument(`
		  globalThis.fakeHIDCombined = true;
		  globalThis.fakeHIDPaired = true;
		` + fakeHID + `;
		  navigator.hid.requestDevice = () => {
		    globalThis.unexpectedChooser = true;
		    throw new Error("already granted");
		  };
		`).Do(ctx)
		return err
	})
	a := openAppWith(t, []chromedp.Action{installHID}, nil)
	a.waitText(t, "#sm-state", "Connected, waiting for data")
	a.send(t, 1, 0x5e, 0x01, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	a.waitText(t, "#sm-summary", "1 reports  (id 1: 1)")
	var chooser bool
	a.eval(t, `globalThis.unexpectedChooser === true`, &chooser)
	require.False(t, chooser)
}

// TestSpaceMouseChoosesMotionInterface covers a receiver whose auxiliary
// interface comes before its multi-axis interface in the chooser result.
func TestSpaceMouseChoosesMotionInterface(t *testing.T) {
	a := openApp(t)
	var ok bool
	a.eval(t, `globalThis.fakeHIDCombined = true; `+fakeHID+`;
	  const request = navigator.hid.requestDevice;
	  const paired = navigator.hid.getDevices;
	  const auxiliary = new EventTarget();
	  Object.assign(auxiliary, {
	    vendorId: 0x256f, productId: 0xc652, productName: "3Dconnexion Universal Receiver",
	    opened: false, collections: [{ usagePage: 0xff00, usage: 1, inputReports: [{ reportId: 16 }] }],
	    open: async () => { auxiliary.opened = true; },
	  });
	  navigator.hid.requestDevice = async () => [auxiliary, ...(await request())];
	  navigator.hid.getDevices = async () => [auxiliary, ...(await paired())];
	  Object.defineProperty(navigator, "clipboard", {
	    value: { writeText: async (text) => { globalThis.copiedDiagnostics = text; } },
	  });
	  true`, &ok)
	a.click(t, "#sm-connect")
	a.waitText(t, "#sm-state", "Connected, waiting for data")
	a.send(t, 1, 0x5e, 0x01, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	a.waitText(t, "#sm-summary", "1 reports  (id 1: 1)")
	a.waitText(t, "#sm-devices", "0xff00:0x0001 input IDs 16")
	a.waitText(t, "#sm-devices", "0x0001:0x0008 input IDs 1")
	a.click(t, "#sm-copy")
	a.waitText(t, "#sm-hint", "Diagnostics copied.")
	var copied string
	a.eval(t, `globalThis.copiedDiagnostics`, &copied)
	require.Contains(t, copied, "closed  model table: 3Dconnexion Universal Receiver  0xff00:0x0001 input IDs 16")
	require.Contains(t, copied, "open  model table: 3Dconnexion Universal Receiver  0x0001:0x0008 input IDs 1  1 reports")
}

// TestSpaceMouseNoData checks that a lone interface with a different usage
// can still connect. The no-data hint goes away with the first report.
func TestSpaceMouseNoData(t *testing.T) {
	a := openApp(t)
	var ok bool
	a.eval(t, `globalThis.fakeHIDUsage = 0; `+fakeHID+`; true`, &ok)
	a.click(t, "#sm-connect")
	a.waitText(t, "#sm-hint", "Is 3DxWare running?")
	a.eval(t, `fakeHIDSend(2, [0, 0, 0, 0, 0, 0]); true`, &ok)
	a.waitText(t, "#sm-state", "receiving data")
	var hidden bool
	a.eval(t, `document.getElementById("sm-hint").hidden`, &hidden)
	require.True(t, hidden)
}

// TestSpaceMouseStates catches unclear connect, disconnect and refusal states:
// a refused prompt says permission denied, a cancelled one says no device was
// chosen, Disconnect closes the device and
// unplugging an open device returns to idle.
func TestSpaceMouseStates(t *testing.T) {
	a := openApp(t)
	var ok bool
	a.eval(t, fakeHID+`; globalThis.fakeHIDDeny = "NotAllowedError"; true`, &ok)
	a.click(t, "#sm-connect")
	a.waitText(t, "#sm-state", "Permission denied")
	var state string
	a.eval(t, `document.getElementById("sm-state").dataset.state`, &state)
	require.Equal(t, "denied", state)

	a.eval(t, `globalThis.fakeHIDDeny = "NotFoundError"; true`, &ok)
	a.click(t, "#sm-connect")
	a.waitText(t, "#sm-state", "No device was chosen")
	a.eval(t, `document.getElementById("sm-state").dataset.state`, &state)
	require.Equal(t, "denied", state)

	a.eval(t, `globalThis.fakeHIDDeny = false; true`, &ok)
	a.click(t, "#sm-connect")
	a.waitText(t, "#sm-state", "Connected")
	a.click(t, "#sm-disconnect")
	a.waitText(t, "#sm-state", "Disconnected.")

	a.click(t, "#sm-connect")
	a.waitText(t, "#sm-state", "Connected")
	a.eval(t, `fakeHIDUnplug(); true`, &ok)
	a.waitText(t, "#sm-state", "Device disconnected.")
}
