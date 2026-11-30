package output_test

import (
	"bytes"
	"image/color"
	"image/png"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/output"
	"github.com/stretchr/testify/require"
)

// TestPNGRoundTrip catches a flipped, shifted or colour-swapped export: a 3 x 2
// image whose six pixels are all different decodes to the same pixels at the
// same positions, rows top-down, with the size intact.
func TestPNGRoundTrip(t *testing.T) {
	rgba := []byte{
		// row 0
		255, 0, 0, 255, 0, 255, 0, 255, 0, 0, 255, 255,
		// row 1
		16, 32, 64, 255, 159, 191, 223, 255, 1, 2, 3, 255,
	}
	data, err := output.PNG(3, 2, rgba)
	require.NoError(t, err)
	require.Equal(t, []byte("\x89PNG\r\n\x1a\n"), data[:8])

	img, err := png.Decode(bytes.NewReader(data))
	require.NoError(t, err)
	require.Equal(t, 3, img.Bounds().Dx())
	require.Equal(t, 2, img.Bounds().Dy())
	for y := range 2 {
		for x := range 3 {
			i := 4 * (3*y + x)
			want := color.NRGBA{R: rgba[i], G: rgba[i+1], B: rgba[i+2], A: rgba[i+3]}
			got, ok := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			require.True(t, ok)
			require.Equal(t, want, got, "pixel (%d, %d)", x, y)
		}
	}
}

// TestPNGRejectsBadSizes catches an encoder that trusts its dimensions: zero,
// negative and overflowing sizes, and a length that does not match, are ErrSize
// before anything is allocated.
func TestPNGRejectsBadSizes(t *testing.T) {
	cases := []struct {
		name    string
		w, h, n int
	}{
		{"zero width", 0, 2, 0},
		{"negative height", 2, -1, 8},
		{"too many pixels", 1 << 20, 1 << 20, 4},
		{"overflow", 1 << 62, 4, 4},
		{"short", 2, 2, 15},
		{"long", 2, 2, 17},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := output.PNG(c.w, c.h, make([]byte, c.n))
			require.ErrorIs(t, err, output.ErrSize)
		})
	}
}
