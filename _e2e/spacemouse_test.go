package e2e_test

import (
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/require"
)

// fakeHID replaces navigator.hid with one device that opens, lists a collection
// and lets the test deliver input reports, so the page's SpaceMouse block runs
// without hardware. The reports are the oracle: bytes written by hand.
const fakeHID = `(() => {
  const dev = new EventTarget();
  Object.assign(dev, {
    vendorId: 0x256f, productId: 0xc632, productName: "SpaceMouse Pro Wireless", opened: false,
    collections: [{ usagePage: 1, usage: 8, type: 1, children: [], outputReports: [], featureReports: [],
      inputReports: [{ reportId: 1, items: [{ usagePage: 1, usages: [48, 49, 50], reportSize: 16, reportCount: 3,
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
	a.eval(t, `fakeHIDSend(1, [1, 0, 255, 255, 94, 1]); fakeHIDSend(3, [5, 0]); true`, &ok)
	a.waitText(t, "#sm-state", "receiving data")
	a.waitText(t, "#sm-log", "id=1 len=6 01 00")
	a.waitText(t, "#sm-log", "5e 01")
	a.waitText(t, "#sm-log", "translation x=1 y=-1 z=350")
	a.waitText(t, "#sm-log", "id=3 len=2 05 00  buttons 0x5")
	a.waitText(t, "#sm-summary", "2 reports  (id 1: 1  id 3: 1)")
	require.Contains(t, a.text(t, "#sm-descriptor-text"), `"reportId": 1`)
	require.Contains(t, a.text(t, "#sm-devices"), "SpaceMouse Pro Wireless (receiver), 15 buttons")
}

// TestSpaceMouseNoData catches a silent failure: a device that opens and sends
// nothing leaves the driver hint visible, and the hint goes away with the first
// report.
func TestSpaceMouseNoData(t *testing.T) {
	a := openApp(t)
	var ok bool
	a.eval(t, fakeHID+`; true`, &ok)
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
