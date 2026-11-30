package spacemouse_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/spacemouse"
	"github.com/stretchr/testify/require"
)

// TestSettingsRoundTrip catches settings lost or changed by a save and load: a
// configured navigator saved and loaded into a fresh one has the same
// configuration and buttons, and a second save is the same text.
func TestSettingsRoundTrip(t *testing.T) {
	a := spacemouse.NewNavigator()
	c := a.Config()
	c.Sensitivity, c.DeadZone, c.Dominant, c.Orbit = 2.5, 0.25, true, false
	c.Invert[spacemouse.AxisRy] = true
	a.SetConfig(c)
	require.NoError(t, a.Buttons().Assign(12, "view top"))
	a.Buttons().Clear(1)
	text, err := a.MarshalSettings()
	require.NoError(t, err)

	b := spacemouse.NewNavigator()
	require.NoError(t, b.LoadSettings(text))
	require.Equal(t, c, b.Config())
	require.Equal(t, []spacemouse.ButtonEntry{{Button: 0, Action: "fit"}, {Button: 12, Action: "view top"}},
		b.Buttons().Entries())
	again, err := b.MarshalSettings()
	require.NoError(t, err)
	require.Equal(t, string(text), string(again))
}

// TestSettingsRefusals catches a bad settings text being half applied: each
// hostile or broken text is ErrSettings and the navigator keeps what it had.
func TestSettingsRefusals(t *testing.T) {
	good := `{"format":"decad-viewer-spacemouse","version":1,"enabled":true,"sensitivity":1,"deadZone":0.1,` +
		`"pan":true,"orbit":true,"zoom":true,"dominant":false,"invert":[false,false,false,false,false,false],` +
		`"buttons":{"3":"fit"}}`
	n := spacemouse.NewNavigator()
	require.NoError(t, n.LoadSettings([]byte(good)))
	before, err := n.MarshalSettings()
	require.NoError(t, err)

	replace := func(old, repl string) string {
		require.Contains(t, good, old)
		return strings.Replace(good, old, repl, 1)
	}
	bad := map[string]string{
		"not json":         "{",
		"empty":            "",
		"wrong format":     replace("decad-viewer-spacemouse", "other"),
		"wrong version":    replace(`"version":1`, `"version":2`),
		"unknown member":   replace(`"pan":true`, `"pan":true,"extra":1`),
		"trailing data":    good + " {}",
		"sensitivity low":  replace(`"sensitivity":1`, `"sensitivity":0`),
		"sensitivity high": replace(`"sensitivity":1`, `"sensitivity":6`),
		"dead zone":        replace(`"deadZone":0.1`, `"deadZone":0.95`),
		"dead zone neg":    replace(`"deadZone":0.1`, `"deadZone":-0.1`),
		"invert length":    replace(`[false,false,false,false,false,false]`, `[false]`),
		"button text":      replace(`"3":"fit"`, `"x":"fit"`),
		"button range":     replace(`"3":"fit"`, `"64":"fit"`),
		"button negative":  replace(`"3":"fit"`, `"-1":"fit"`),
		"bad action":       replace(`"3":"fit"`, `"3":"remove-body 0"`),
		"wrong type":       replace(`"enabled":true`, `"enabled":"yes"`),
		"over the limit":   good + strings.Repeat(" ", spacemouse.MaxSettingsBytes),
	}
	for name, text := range bad {
		t.Run(name, func(t *testing.T) {
			require.ErrorIs(t, n.LoadSettings([]byte(text)), spacemouse.ErrSettings)
			after, err := n.MarshalSettings()
			require.NoError(t, err)
			require.Equal(t, string(before), string(after))
		})
	}
}

// FuzzLoadSettings catches panics and half-applied state on crafted settings:
// the load either errors with ErrSettings and changes nothing, or leaves a
// configuration in range that saves and loads to the same text.
func FuzzLoadSettings(f *testing.F) {
	seed, err := spacemouse.NewNavigator().MarshalSettings()
	require.NoError(f, err)
	f.Add(seed)
	f.Add([]byte(`{"format":"decad-viewer-spacemouse","version":1,"sensitivity":1e999}`))
	f.Add([]byte(`{`))
	f.Fuzz(func(t *testing.T, data []byte) {
		n := spacemouse.NewNavigator()
		before, err := n.MarshalSettings()
		require.NoError(t, err)
		if err := n.LoadSettings(data); err != nil {
			require.ErrorIs(t, err, spacemouse.ErrSettings)
			after, err := n.MarshalSettings()
			require.NoError(t, err)
			require.Equal(t, string(before), string(after))
			return
		}
		c := n.Config()
		require.GreaterOrEqual(t, c.Sensitivity, spacemouse.MinSensitivity)
		require.LessOrEqual(t, c.Sensitivity, float64(spacemouse.MaxSensitivity))
		require.GreaterOrEqual(t, c.DeadZone, 0.0)
		require.LessOrEqual(t, c.DeadZone, spacemouse.MaxDeadZone)
		text, err := n.MarshalSettings()
		require.NoError(t, err)
		require.True(t, json.Valid(text))
		m := spacemouse.NewNavigator()
		require.NoError(t, m.LoadSettings(text))
		again, err := m.MarshalSettings()
		require.NoError(t, err)
		require.Equal(t, string(text), string(again))
	})
}

// FuzzNavigator catches NaN, infinity or an unbounded step from any report
// sequence and configuration: every motion is finite and within the rates times
// the capped frame time.
func FuzzNavigator(f *testing.F) {
	f.Add(uint8(1), []byte{0x5e, 0x01, 0, 0, 0xa2, 0xfe}, 0.1, 1.0, uint8(0))
	f.Add(uint8(2), []byte{0, 0x80, 0xff, 0x7f, 0, 0}, 0.0, 5.0, uint8(0xff))
	f.Add(uint8(3), []byte{0xff, 0xff}, 0.9, 0.05, uint8(7))
	f.Fuzz(func(t *testing.T, id uint8, data []byte, dead, sens float64, flags uint8) {
		n := spacemouse.NewNavigator()
		c := n.Config()
		c.DeadZone, c.Sensitivity = dead, sens
		c.Pan, c.Orbit, c.Zoom, c.Dominant = flags&1 != 0, flags&2 != 0, flags&4 != 0, flags&8 != 0
		c.Invert[flags%6] = flags&16 != 0
		n.SetConfig(c)
		if r, err := spacemouse.Decode(id, data); err == nil {
			n.Apply(r)
		}
		limit := spacemouse.MaxSensitivity * spacemouse.MaxStep * 1.000001 // slack for rounding order
		m := n.Motion(spacemouse.MaxStep * 2)
		for _, v := range []float64{m.Azimuth, m.Elevation, m.PanX, m.PanY, m.Zoom} {
			require.False(t, v != v || v > 1e300 || v < -1e300, "finite")
		}
		require.LessOrEqual(t, abs(m.PanX), spacemouse.PanRate*limit)
		require.LessOrEqual(t, abs(m.PanY), spacemouse.PanRate*limit)
		require.LessOrEqual(t, abs(m.Zoom), spacemouse.ZoomRate*limit)
		require.LessOrEqual(t, abs(m.Azimuth), spacemouse.OrbitRate*limit)
		require.LessOrEqual(t, abs(m.Elevation), spacemouse.OrbitRate*limit)
	})
}

func abs(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
