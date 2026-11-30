// Package output encodes what the viewer exports. PNG turns a read-back
// framebuffer into a PNG file. The package imports no syscall/js.
package output

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
)

// ErrSize marks an image whose dimensions are not positive, whose pixel count
// exceeds MaxPixels, or whose byte length does not match its dimensions.
var ErrSize = errors.New("output: bad image size")

// MaxPixels is the most pixels PNG encodes: 16384 x 8192.
const MaxPixels = 1 << 27

// PNG encodes an RGBA image to PNG. rgba holds width*height*4 bytes with rows
// top-down, as Renderer.Read returns them, and non-premultiplied alpha. The
// viewer's frames are opaque, so premultiplication does not matter for them.
// It returns ErrSize for a size that does not fit.
func PNG(width, height int, rgba []byte) ([]byte, error) {
	if width <= 0 || height <= 0 || width > MaxPixels/height {
		return nil, fmt.Errorf("%w: %d x %d", ErrSize, width, height)
	}
	if len(rgba) != width*height*4 {
		return nil, fmt.Errorf("%w: %d bytes for %d x %d", ErrSize, len(rgba), width, height)
	}
	img := &image.NRGBA{Pix: rgba, Stride: 4 * width, Rect: image.Rect(0, 0, width, height)}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
