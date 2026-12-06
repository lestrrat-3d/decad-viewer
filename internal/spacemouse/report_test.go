package spacemouse_test

import (
	"errors"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/spacemouse"
	"github.com/stretchr/testify/require"
)

// TestDecodeAxes catches byte-order, sign and axis-order errors in the
// translation and rotation reports. The oracle is hand-written bytes: low byte
// first, two's complement.
func TestDecodeAxes(t *testing.T) {
	data := []byte{0x01, 0x00, 0xff, 0xff, 0x5e, 0x01} // 1, -1, 350
	tr, err := spacemouse.Decode(spacemouse.ReportTranslation, data)
	require.NoError(t, err)
	require.Equal(t, spacemouse.KindTranslation, tr.Kind)
	require.Equal(t, [3]int16{1, -1, 350}, tr.Axes)

	rot, err := spacemouse.Decode(spacemouse.ReportRotation, []byte{0x00, 0x80, 0xff, 0x7f, 0x00, 0x01})
	require.NoError(t, err)
	require.Equal(t, spacemouse.KindRotation, rot.Kind)
	require.Equal(t, [3]int16{-32768, 32767, 256}, rot.Axes)
}

// TestDecodeCombinedMotion catches dropped rotation, swapped axes and truncation.
func TestDecodeCombinedMotion(t *testing.T) {
	// Combined report 1 uses the Universal Receiver's six-axis layout.
	payload := []byte{0x5e, 1, 0xf6, 0xff, 50, 0, 0x00, 0xff, 80, 0, 0x9c, 0xff}
	r, err := spacemouse.DecodeWithLayout(1, payload, true)
	require.NoError(t, err)
	require.Equal(t, spacemouse.KindMotion, r.Kind)
	require.Equal(t, [3]int16{350, -10, 50}, r.Axes)
	require.Equal(t, [3]int16{-256, 80, -100}, r.Rotation)
	require.Equal(t, "translation x=350 y=-10 z=50 rotation rx=-256 ry=80 rz=-100", r.String())
	n := noDeadZone()
	n.Apply(r)
	want := noDeadZone()
	feed(t, want, r.Axes, r.Rotation)
	require.Equal(t, want.Motion(0.01), n.Motion(0.01))
	_, err = spacemouse.DecodeWithLayout(1, payload[:11], true)
	require.ErrorIs(t, err, spacemouse.ErrShort)
}

// TestDecodeButtons catches a wrong bit order or width in the button bitmask.
func TestDecodeButtons(t *testing.T) {
	b, err := spacemouse.Decode(spacemouse.ReportButtons, []byte{0x05, 0x80})
	require.NoError(t, err)
	require.Equal(t, spacemouse.KindButtons, b.Kind)
	require.Equal(t, uint64(1)<<15|1<<2|1, b.Buttons)

	long, err := spacemouse.Decode(spacemouse.ReportButtons, []byte{1, 0, 0, 0, 0, 0, 0, 0x80, 0xff})
	require.NoError(t, err)
	require.Equal(t, uint64(1)<<63|1, long.Buttons, "bytes past the eighth are ignored")
}

// TestDecodeRefusals catches a short or unknown report being read as zeros.
func TestDecodeRefusals(t *testing.T) {
	_, err := spacemouse.Decode(spacemouse.ReportTranslation, []byte{1, 2, 3, 4, 5})
	require.ErrorIs(t, err, spacemouse.ErrShort)
	_, err = spacemouse.Decode(spacemouse.ReportButtons, nil)
	require.ErrorIs(t, err, spacemouse.ErrShort)
	r, err := spacemouse.Decode(9, []byte{1, 2, 3, 4, 5, 6})
	require.ErrorIs(t, err, spacemouse.ErrUnknown)
	require.Equal(t, spacemouse.KindUnknown, r.Kind)
}

// TestReportString catches the diagnostic line disagreeing with the decoded
// values.
func TestReportString(t *testing.T) {
	r, err := spacemouse.Decode(spacemouse.ReportTranslation, []byte{0x0a, 0, 0xf6, 0xff, 0, 0})
	require.NoError(t, err)
	require.Equal(t, "translation x=10 y=-10 z=0", r.String())
	b, err := spacemouse.Decode(spacemouse.ReportButtons, []byte{0x03})
	require.NoError(t, err)
	require.Equal(t, "buttons 0x3", b.String())
}

// TestLookup catches a model table that loses an entry or confuses vendors.
func TestLookup(t *testing.T) {
	p, ok := spacemouse.Lookup(0x256f, 0xc632)
	require.True(t, ok)
	require.Equal(t, 15, p.Buttons)
	_, ok = spacemouse.Lookup(0x046d, 0xc632)
	require.False(t, ok)
	receiver, ok := spacemouse.Lookup(0x256f, 0xc652)
	require.True(t, ok)
	require.Equal(t, "3Dconnexion Universal Receiver", receiver.Name)
	require.Len(t, spacemouse.Products(), 8)
	require.Equal(t, []uint16{0x256f, 0x046d}, spacemouse.VendorIDs())
}

// FuzzDecode catches panics and impossible results on arbitrary report bytes:
// it either errors with a known sentinel or returns a report of its kind.
func FuzzDecode(f *testing.F) {
	f.Add(uint8(1), []byte{1, 0, 255, 255, 94, 1})
	f.Add(uint8(2), []byte{0, 128, 255, 127, 0, 1})
	f.Add(uint8(3), []byte{5, 128})
	f.Add(uint8(0), []byte(nil))
	f.Fuzz(func(t *testing.T, id uint8, data []byte) {
		r, err := spacemouse.Decode(id, data)
		if err != nil {
			require.True(t, errors.Is(err, spacemouse.ErrShort) || errors.Is(err, spacemouse.ErrUnknown))
			require.Equal(t, spacemouse.KindUnknown, r.Kind)
			return
		}
		want := map[uint8]spacemouse.Kind{
			1: spacemouse.KindTranslation, 2: spacemouse.KindRotation, 3: spacemouse.KindButtons,
		}[id]
		require.Equal(t, want, r.Kind)
		require.NotEmpty(t, r.String())
	})
}
