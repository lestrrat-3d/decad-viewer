package session_test

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/decad-viewer/internal/session"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/stretchr/testify/require"
)

// fuzzRecord is one fuzz input event: a selector byte, a pointer id byte, a
// modifier byte and four float64 values taken bit for bit.
const fuzzRecord = 3 + 4*8

// applyFuzz drives the session with the events encoded in data.
func applyFuzz(s *session.Session, data []byte) int {
	n := 0
	for ; len(data) >= fuzzRecord; data = data[fuzzRecord:] {
		f := func(i int) float64 { return math.Float64frombits(binary.LittleEndian.Uint64(data[3+8*i:])) }
		mods := session.Mods{Shift: data[2]&1 != 0, Ctrl: data[2]&2 != 0, Alt: false, Meta: false}
		id := int(data[1] % 3)
		switch data[0] % 9 {
		case 0, 1, 2, 3:
			s.Pointer(session.PointerEvent{Kind: session.PointerKind(data[0] % 4), ID: id, Touch: data[2]&4 != 0, X: f(0), Y: f(1), Button: int(data[2]>>3) % 3, Mods: mods})
		case 4, 5:
			s.Wheel(session.WheelEvent{
				X: f(0), Y: f(1), DX: f(2), DY: f(3), Mode: session.WheelMode(data[1] % 3), PixelScale: f(0), Mods: mods,
			})
		case 6:
			s.Key(session.KeyEvent{Key: string([]byte{"12345671fpP+-"[data[1]%13]}), Mods: mods})
		case 7:
			s.Key(session.KeyEvent{Key: []string{"ArrowLeft", "ArrowRight", "ArrowUp", "ArrowDown"}[data[1]%4], Mods: mods})
		case 8:
			s.Navigate(session.Navigation{Azimuth: f(0), Elevation: f(1), PanX: f(2), PanY: f(3), Zoom: f(0) - f(1)})
		}
		n++
	}
	return n
}

func fuzzSeed(sel, id, mods byte, v ...float64) []byte {
	b := make([]byte, fuzzRecord)
	b[0], b[1], b[2] = sel, id, mods
	for i, x := range v {
		binary.LittleEndian.PutUint64(b[3+8*i:], math.Float64bits(x))
	}
	return b
}

// FuzzSessionInput catches NaN propagation, gimbal flips and divide-by-zero in
// the gesture layer: after any pointer, wheel and key sequence the camera is
// finite and its basis orthonormal within the bound for the sequence length.
func FuzzSessionInput(f *testing.F) {
	f.Add(append(fuzzSeed(0, 0, 4, 10, 10), fuzzSeed(1, 0, 4, 1e300, -1e300)...))
	f.Add(append(append(fuzzSeed(0, 0, 4, 100, 64), fuzzSeed(0, 1, 4, 100, 64)...), fuzzSeed(1, 1, 4, 100, 64)...))
	f.Add(fuzzSeed(4, 0, 2, 5, 5, 0, math.NaN()))
	f.Add(fuzzSeed(5, 1, 0, 1e9, 1e9, math.Inf(1), -1e300))
	f.Add(append(fuzzSeed(6, 5, 0), fuzzSeed(7, 1, 1)...))
	f.Add(append(fuzzSeed(8, 0, 0, 0.25, 0.25, 0.125, -0.125), fuzzSeed(8, 0, 0, 1e300, math.NaN(), math.Inf(1), -3)...))
	f.Fuzz(func(t *testing.T, data []byte) {
		for _, proj := range []scene.Projection{scene.Perspective, scene.Orthographic} {
			s := newBoxSession(t)
			if proj == scene.Orthographic {
				_, err := s.Command("projection", "ortho")
				require.NoError(t, err)
			}
			n := applyFuzz(s, data)
			c := s.Camera()
			for _, v := range []float64{
				c.Eye.X, c.Eye.Y, c.Eye.Z, c.Target.X, c.Target.Y, c.Target.Z, c.Up.X, c.Up.Y, c.Up.Z,
				c.HalfHeight, c.FovY, c.Near, c.Far,
			} {
				require.False(t, math.IsNaN(v) || math.IsInf(v, 0), "non-finite camera after %d events", n)
			}
			r, u, fw, ok := c.Basis()
			require.True(t, ok, "basis undefined after %d events", n)
			for _, v := range []float64{r.Len(), u.Len(), fw.Len()} {
				require.InDelta(t, 1, v, vtest.Bound(1, 64*(n+1)))
			}
		}
	})
}
