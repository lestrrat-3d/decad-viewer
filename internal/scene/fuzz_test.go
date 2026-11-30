package scene_test

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/stretchr/testify/require"
)

// eventSize is one fuzz event: a kind byte and two float64 deltas.
const eventSize = 17

// decodeEvents turns bytes into events. The floats are taken bit-for-bit, so
// NaN, infinities and huge values all occur.
func decodeEvents(data []byte) []scene.Event {
	var out []scene.Event
	for len(data) >= eventSize {
		out = append(out, scene.Event{
			Kind: scene.EventKind(data[0] % 3),
			DX:   math.Float64frombits(binary.LittleEndian.Uint64(data[1:])),
			DY:   math.Float64frombits(binary.LittleEndian.Uint64(data[9:])),
		})
		data = data[eventSize:]
	}
	return out
}

func encodeEvent(kind scene.EventKind, dx, dy float64) []byte {
	b := make([]byte, eventSize)
	b[0] = byte(kind)
	binary.LittleEndian.PutUint64(b[1:], math.Float64bits(dx))
	binary.LittleEndian.PutUint64(b[9:], math.Float64bits(dy))
	return b
}

// FuzzCameraEvents catches NaN propagation and gimbal flips: after any event
// sequence on either projection, every camera field is finite and the basis is
// orthonormal within the bound for the sequence length.
func FuzzCameraEvents(f *testing.F) {
	f.Add(encodeEvent(scene.EventOrbit, 100, -40))
	f.Add(encodeEvent(scene.EventOrbit, 0, 1e9))
	f.Add(encodeEvent(scene.EventPan, math.NaN(), 3))
	f.Add(encodeEvent(scene.EventZoom, 0, math.Inf(1)))
	f.Add(append(encodeEvent(scene.EventZoom, 0, -1<<30), encodeEvent(scene.EventOrbit, 1e300, 1e300)...))

	vp := scene.Viewport{Width: 640, Height: 480}
	f.Fuzz(func(t *testing.T, data []byte) {
		events := decodeEvents(data)
		for _, p := range []scene.Projection{scene.Perspective, scene.Orthographic} {
			s := scene.Fit(boxBounds(1), vp.Aspect(), p)
			for _, ev := range events {
				s.Apply(ev, vp)
			}
			c := s.Camera
			for _, v := range []float64{
				c.Eye.X, c.Eye.Y, c.Eye.Z, c.Target.X, c.Target.Y, c.Target.Z, c.Up.X, c.Up.Y, c.Up.Z,
				c.HalfHeight, c.FovY, c.Near, c.Far,
			} {
				require.False(t, math.IsNaN(v) || math.IsInf(v, 0), "non-finite camera after %d events", len(events))
			}
			// Each event adds at most a few dozen rounding steps to the basis.
			requireOrthonormal(t, c, 64*(len(events)+1))
		}
	})
}
