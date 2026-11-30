package e2e_test

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

// capRGB is the cap colour of the viewer (agent-docs/design.md) in 8-bit.
var capRGB = [3]byte{byte(math.Round(0.875 * 255)), byte(math.Round(0.375 * 255)), byte(math.Round(0.25 * 255))}

// topDown looks straight down at (10, y) from 60 mm above z = zc, 8 px per mm,
// with +Y up the screen so (10, y) is the frame centre.
func topDown(y, zc float64) view {
	const x = 10
	return view{
		Projection: "ortho", Eye: [3]float64{x, y, zc + 60}, Target: [3]float64{x, y, zc}, Up: [3]float64{0, 1, 0},
		HalfHeightMM: frameSize / 2 / pxPerMM, FovYDeg: 45,
	}
}

// TestViewerSectionCap catches a cut with no cap, a cap in the wrong place and a
// cap that follows the clipped mesh instead of the cross-section: looking down
// at the box cut at z = 2.5, the footprint (x 0..20, y 0..10, columns 48..208 and
// rows 88..168) is the flat cap colour with no shading, just outside it is the
// clear colour, and without the cut the same pixels are the top face. Flipped, the
// top face (kept, and nearer than the cap) shows again.
func TestViewerSectionCap(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "box"))
	v.draw(t, topDown(5, 2.5))
	top := lambert(solid, [3]float64{0, 0, 1})
	inside := [][2]int{{frameSize / 2, frameSize / 2}, {52, 92}, {204, 164}, {52, 164}, {204, 92}}
	outside := [][2]int{{44, 92}, {212, 92}, {128, 84}, {128, 172}}

	f := v.render(t)
	for _, p := range inside {
		near(t, top, f.at(p[0], p[1]), "uncut top at %v", p)
	}

	require.Empty(t, v.run(t, "section-axis", "z"))
	require.Empty(t, v.run(t, "section", "on"))
	f = v.render(t)
	for _, p := range inside {
		near(t, capRGB, f.at(p[0], p[1]), "cap at %v", p)
	}
	for _, p := range outside {
		require.Equal(t, clearRGB, f.at(p[0], p[1]), "outside the footprint at %v", p)
	}

	require.Empty(t, v.run(t, "section-flip", ""))
	f = v.render(t)
	for _, p := range inside {
		near(t, top, f.at(p[0], p[1]), "flipped, top face at %v", p)
	}

	require.Empty(t, v.run(t, "section", "off"))
	f = v.render(t)
	near(t, top, f.at(frameSize/2, frameSize/2), "cut off")
	v.requireNoPanics(t)
}

// TestViewerSectionCavity catches a cap that ignores the inner shell: the cavity
// cube is 20 mm with a 10 mm void. Cut at the middle, the wall pixels (x = 2.5 mm)
// are the cap colour while the void pixels show the cavity floor, shaded like an
// upward face, not the cap.
func TestViewerSectionCavity(t *testing.T) {
	v := openViewer(t)
	_, _ = v.load(t, corpus(t, "cavity"))
	require.Empty(t, v.run(t, "section-axis", "z"))
	require.Empty(t, v.run(t, "section", "on"))
	v.draw(t, topDown(10, 10))
	f := v.render(t)

	wall := int(frameSize/2 - 7.5*pxPerMM) // x = 2.5 mm
	near(t, capRGB, f.at(wall, frameSize/2), "wall is cut")
	near(t, capRGB, f.at(frameSize-wall, frameSize/2), "far wall is cut")
	near(t, lambert(solid, [3]float64{0, 0, 1}), f.at(frameSize/2, frameSize/2), "void shows the floor")
	require.NotEqual(t, capRGB, f.at(frameSize/2+20, frameSize/2-20))
	v.requireNoPanics(t)
}
