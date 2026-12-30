package spacemouse_test

import (
	"math"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/spacemouse"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/stretchr/testify/require"
)

// feed applies synthesized translation and rotation reports to a navigator,
// the way the page delivers them: the payload is six hand-built bytes.
func feed(t *testing.T, n *spacemouse.Navigator, tr, rot [3]int16) {
	t.Helper()
	enc := func(a [3]int16) []byte {
		b := make([]byte, 0, 6)
		for _, v := range a {
			b = append(b, byte(uint16(v)), byte(uint16(v)>>8)) //nolint:gosec // two's complement bytes
		}
		return b
	}
	for id, a := range map[uint8][3]int16{spacemouse.ReportTranslation: tr, spacemouse.ReportRotation: rot} {
		r, err := spacemouse.Decode(id, enc(a))
		require.NoError(t, err)
		n.Apply(r)
	}
}

// noDeadZone returns a navigator with the dead zone off, so the expected
// motions are plain products of the documented rates. Every value is a power of
// two or an integer multiple of one, so the arithmetic is exact in binary64.
func noDeadZone() *spacemouse.Navigator {
	n := spacemouse.NewNavigator()
	c := n.Config()
	c.DeadZone = 0
	n.SetConfig(c)
	return n
}

// TestMotionAxes catches a wrong axis, sign or rate in the six-axis mapping:
// full deflection of one axis for half a second gives the hand-worked motion
// (pan 0.5 view heights per second, orbit 2 rad/s, zoom 1 octave/s) for 1/16 s.
// One frame of dt = 1/16 s at full deflection and sensitivity 1, worked from
// the documented rates; every value is exact in binary64.
const (
	dt    = 0.0625
	pan   = 0.03125
	zoom  = 0.0625
	orbit = 0.125
)

// mot builds a Motion with every field set.
func mot(azimuth, elevation, panX, panY, zoom float64) spacemouse.Motion {
	var m spacemouse.Motion
	m.Azimuth, m.Elevation, m.PanX, m.PanY, m.Zoom = azimuth, elevation, panX, panY, zoom
	return m
}

func TestMotionAxes(t *testing.T) {
	const f = spacemouse.FullScale
	cases := []struct {
		name    string
		tr, rot [3]int16
		want    spacemouse.Motion
	}{
		{"push right pans right", [3]int16{f, 0, 0}, [3]int16{}, mot(0, 0, pan, 0, 0)},
		{"lift pans up", [3]int16{0, 0, -f}, [3]int16{}, mot(0, 0, 0, pan, 0)},
		{"push away zooms in", [3]int16{0, -f, 0}, [3]int16{}, mot(0, 0, 0, 0, zoom)},
		{"pull zooms out", [3]int16{0, f, 0}, [3]int16{}, mot(0, 0, 0, 0, -zoom)},
		{"tilt forward tips up", [3]int16{}, [3]int16{f, 0, 0}, mot(0, orbit, 0, 0, 0)},
		{"tilt right turns right", [3]int16{}, [3]int16{0, f, 0}, mot(orbit, 0, 0, 0, 0)},
		{"twist left turns left", [3]int16{}, [3]int16{0, 0, -f}, mot(-orbit, 0, 0, 0, 0)},
		{"tilt and twist add, capped", [3]int16{}, [3]int16{0, f, f}, mot(orbit, 0, 0, 0, 0)},
		{"beyond full scale is full scale", [3]int16{4 * f, 0, 0}, [3]int16{}, mot(0, 0, pan, 0, 0)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			n := noDeadZone()
			feed(t, n, c.tr, c.rot)
			require.Equal(t, c.want, n.Motion(dt))
		})
	}
}

// TestMotionSensitivityAndStep catches sensitivity not scaling every rate, and
// a frame time that is not clamped or not validated.
func TestMotionSensitivityAndStep(t *testing.T) {
	n := noDeadZone()
	c := n.Config()
	c.Sensitivity = 2
	n.SetConfig(c)
	feed(t, n, [3]int16{spacemouse.FullScale, 0, 0}, [3]int16{})
	require.Equal(t, 2*pan, n.Motion(dt).PanX, "sensitivity 2 doubles the pan")
	require.Equal(t, n.Motion(spacemouse.MaxStep), n.Motion(5), "a long frame counts as the cap")
	require.Equal(t, mot(0, 0, 0, 0, 0), n.Motion(0))
	require.Equal(t, mot(0, 0, 0, 0, 0), n.Motion(-1))
	require.Equal(t, mot(0, 0, 0, 0, 0), n.Motion(math.NaN()))
}

// TestDeadZone catches an axis inside the dead zone moving the camera, and a
// jump at its edge: the range above the zone is stretched, so a value just past
// the edge moves almost nothing and full scale moves fully.
func TestDeadZone(t *testing.T) {
	n := spacemouse.NewNavigator()
	c := n.Config()
	c.DeadZone = 0.25
	n.SetConfig(c)
	feed(t, n, [3]int16{87, 0, 0}, [3]int16{}) // 87 / 350 < 0.25
	require.False(t, n.Active())
	require.Equal(t, mot(0, 0, 0, 0, 0), n.Motion(dt))
	feed(t, n, [3]int16{spacemouse.FullScale, 0, 0}, [3]int16{})
	require.True(t, n.Active())
	require.Equal(t, pan, n.Motion(dt).PanX, "full scale moves fully")
	feed(t, n, [3]int16{89, 0, 0}, [3]int16{}) // just past the edge: (89/350 - 0.25) / 0.75
	want := (89.0/spacemouse.FullScale - 0.25) / 0.75 * pan
	require.InDelta(t, want, n.Motion(dt).PanX, vtest.Bound(1, 8))
}

// TestAxisLocks catches a lock that lets its motion through: each of pan,
// orbit and zoom off silences exactly its axes, and dominant keeps only the
// strongest axis.
func TestAxisLocks(t *testing.T) {
	const f = spacemouse.FullScale
	all := func(mut func(*spacemouse.Config)) spacemouse.Motion {
		n := noDeadZone()
		c := n.Config()
		mut(&c)
		n.SetConfig(c)
		feed(t, n, [3]int16{f, -f, -f}, [3]int16{f, f, 0})
		return n.Motion(dt)
	}
	full := all(func(*spacemouse.Config) {})
	// Ty ties the pan axes, so the report zooms and does not pan.
	require.Equal(t, mot(orbit, orbit, 0, 0, zoom), full)
	require.Equal(t, mot(orbit, orbit, 0, 0, zoom),
		all(func(c *spacemouse.Config) { c.Pan = false }))
	require.Equal(t, mot(0, 0, 0, 0, zoom),
		all(func(c *spacemouse.Config) { c.Orbit = false }))
	require.Equal(t, mot(orbit, orbit, pan, pan, 0),
		all(func(c *spacemouse.Config) { c.Zoom = false }))
	// Dominant: the first of the equal axes left wins, here Ty.
	require.Equal(t, mot(0, 0, 0, 0, zoom), all(func(c *spacemouse.Config) { c.Dominant = true }))
	n := noDeadZone()
	c := n.Config()
	c.Dominant = true
	n.SetConfig(c)
	feed(t, n, [3]int16{100, 0, 0}, [3]int16{0, 0, 200})
	require.InDelta(t, 200.0/spacemouse.FullScale*orbit, n.Motion(dt).Azimuth, vtest.Bound(1, 4))
	require.Zero(t, n.Motion(dt).PanX)
}

// TestInvert catches an invert flag on the wrong axis: flipping Ty flips the
// zoom and not the pan.
func TestInvert(t *testing.T) {
	n := noDeadZone()
	c := n.Config()
	c.Invert[spacemouse.AxisTy] = true
	n.SetConfig(c)
	feed(t, n, [3]int16{spacemouse.FullScale, 0, 0}, [3]int16{})
	require.Equal(t, mot(0, 0, pan, 0, 0), n.Motion(dt))
	feed(t, n, [3]int16{}, [3]int16{})
	feed(t, n, [3]int16{0, -spacemouse.FullScale, 0}, [3]int16{})
	require.Equal(t, mot(0, 0, 0, 0, -zoom), n.Motion(dt))
}

// TestEnabledOffAndReset catches motion while navigation is off, and motion left
// over after the device went away.
func TestEnabledOffAndReset(t *testing.T) {
	n := noDeadZone()
	feed(t, n, [3]int16{spacemouse.FullScale, 0, 0}, [3]int16{})
	c := n.Config()
	c.Enabled = false
	n.SetConfig(c)
	require.False(t, n.Active())
	require.Equal(t, mot(0, 0, 0, 0, 0), n.Motion(dt))
	c.Enabled = true
	n.SetConfig(c)
	require.True(t, n.Active())
	n.Reset()
	require.False(t, n.Active())
}

// TestConfigClamp catches out-of-range or NaN settings reaching the mapping.
func TestConfigClamp(t *testing.T) {
	c := spacemouse.DefaultConfig()
	c.Sensitivity, c.DeadZone = 99, -1
	got := c.Clamp()
	require.Equal(t, float64(spacemouse.MaxSensitivity), got.Sensitivity)
	require.Zero(t, got.DeadZone)
	c.Sensitivity, c.DeadZone = math.NaN(), math.Inf(1)
	got = c.Clamp()
	require.Equal(t, 1.0, got.Sensitivity)
	require.Equal(t, spacemouse.MaxDeadZone, got.DeadZone)
}

// TestButtonEdges catches a held button firing again, and a release firing: a
// press reports its bit once, holding it adds nothing, a second button reports
// only itself.
func TestButtonEdges(t *testing.T) {
	n := spacemouse.NewNavigator()
	press := func(b ...byte) []int {
		r, err := spacemouse.Decode(spacemouse.ReportButtons, b)
		require.NoError(t, err)
		return n.Apply(r)
	}
	require.Equal(t, []int{0}, press(0x01))
	require.Empty(t, press(0x01))
	require.Equal(t, []int{1, 9}, press(0x03, 0x02))
	require.Empty(t, press(0x00, 0x00))
	require.Equal(t, []int{1}, press(0x02))
}

// TestButtonMap catches defaults changing, an unknown action or out-of-range
// button being accepted, and entries out of order.
func TestButtonMap(t *testing.T) {
	n := spacemouse.NewNavigator()
	b := n.Buttons()
	name, arg, err := spacemouse.ParseAction("view top")
	require.NoError(t, err)
	require.Equal(t, "view", name)
	require.Equal(t, "top", arg)
	name, arg, err = spacemouse.ParseAction("fit")
	require.NoError(t, err)
	require.Equal(t, "fit", name)
	require.Empty(t, arg)
	_, _, err = spacemouse.ParseAction("remove-body 0")
	require.ErrorIs(t, err, spacemouse.ErrAction)

	require.NoError(t, b.Assign(7, "view top"))
	require.ErrorIs(t, b.Assign(64, "fit"), spacemouse.ErrAction)
	require.ErrorIs(t, b.Assign(-1, "fit"), spacemouse.ErrAction)
	require.ErrorIs(t, b.Assign(2, "isolate 0"), spacemouse.ErrAction)
	require.Equal(t, []spacemouse.ButtonEntry{
		{Button: 0, Action: "fit"}, {Button: 1, Action: "view iso"}, {Button: 7, Action: "view top"},
	}, b.Entries())
	b.Clear(0)
	_, ok := b.Action(0)
	require.False(t, ok)
}

// TestZoomDoesNotPan catches a zoom push moving the view off its centre: a hand
// pushing the cap also presses or lifts it, during the push and while the cap
// springs back. That must not pan until the cap has been at rest.
func TestZoomDoesNotPan(t *testing.T) {
	n := spacemouse.NewNavigator()
	still := func(tr [3]int16, why string) {
		t.Helper()
		feed(t, n, tr, [3]int16{})
		m := n.Motion(dt)
		require.Zero(t, m.PanX, why)
		require.Zero(t, m.PanY, why)
	}
	still([3]int16{50, -300, 90}, "pushing in")
	require.Positive(t, n.Motion(dt).Zoom)
	still([3]int16{50, -300, -90}, "pushing in, cap lifted")
	still([3]int16{0, -20, -90}, "springing back, zoom already inside the dead zone")
	require.False(t, n.Active(), "nothing else to move")

	feed(t, n, [3]int16{}, [3]int16{})
	feed(t, n, [3]int16{0, 0, -300}, [3]int16{})
	require.Positive(t, n.Motion(dt).PanY, "after rest, lifting pans")

	feed(t, n, [3]int16{0, -300, 0}, [3]int16{})
	n.Reset()
	feed(t, n, [3]int16{0, 0, -300}, [3]int16{})
	require.Positive(t, n.Motion(dt).PanY, "a reset forgets the zoom")

	c := n.Config()
	c.Zoom = false
	n.SetConfig(c)
	feed(t, n, [3]int16{0, -300, -90}, [3]int16{})
	require.Positive(t, n.Motion(dt).PanY, "with zoom locked, the push does not hold back the pan")
}

// TestMixedReportFromRest catches one report that both zooms and moves the view
// off its centre, before any zoom gesture has started.
func TestMixedReportFromRest(t *testing.T) {
	from := func(tr [3]int16, mut func(*spacemouse.Config)) spacemouse.Motion {
		n := spacemouse.NewNavigator()
		c := n.Config()
		mut(&c)
		n.SetConfig(c)
		feed(t, n, tr, [3]int16{})
		return n.Motion(dt)
	}
	keep := func(*spacemouse.Config) {}

	tie := from([3]int16{0, -300, -300}, keep)
	require.Positive(t, tie.Zoom, "a tie is a zoom")
	require.Zero(t, tie.PanY)

	lift := from([3]int16{0, -300, -330}, keep)
	require.Zero(t, lift.Zoom, "a stronger lift is a pan")
	require.Positive(t, lift.PanY)

	side := from([3]int16{330, -300, 0}, keep)
	require.Zero(t, side.Zoom)
	require.Positive(t, side.PanX)

	locked := from([3]int16{0, -300, -330}, func(c *spacemouse.Config) { c.Pan = false })
	require.Positive(t, locked.Zoom, "with pan locked, the lift does not hold back the zoom")
}
