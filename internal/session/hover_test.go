package session_test

import (
	"encoding/json"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/session"
	"github.com/lestrrat-3d/decad-viewer/internal/vtest"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// hoverAtPixel moves the mouse to the pixel and builds the frame that resolves
// the hover.
func hoverAtPixel(s *session.Session, x, y float64) {
	s.Pointer(mouseEv(session.PointerMove, 1, x, y))
	_ = s.Frame()
}

// TestHoverReadout catches a readout that shows the wrong point or item. In the
// top view (8 px per mm, centre pixel (128, 64) on the box's 0,0) pixel
// (192, 48) is the world point (8, 2, 5), all exact. The readout there holds
// that point and the top face; the item names follow the pick mode; a pixel off
// the box has neither; leaving the canvas, or pressing a button, clears it.
func TestHoverReadout(t *testing.T) {
	s := boxTopDown(t)
	_, ok := s.HoverInfo()
	require.False(t, ok, "nothing before the cursor moves")

	hoverAtPixel(s, 192, 48)
	face, _ := faceOnPlane(t, s.Bodies()[0].Mesh, 2, 5)
	h, ok := s.HoverInfo()
	require.True(t, ok)
	require.True(t, h.HasPoint)
	require.Equal(t, r3.Vec{X: 8, Y: 2, Z: 5}, h.Point)
	require.True(t, h.HasItem)
	require.Equal(t, session.Selection{Kind: session.KindFace, Body: 0, Index: face}, h.Item)
	require.Equal(t, "box: face "+itoa(face+1)+" (plane)", h.Label)

	var j struct {
		Point *[3]float64 `json:"point"`
		Label string      `json:"label"`
	}
	require.NoError(t, json.Unmarshal([]byte(s.HoverJSON()), &j))
	require.Equal(t, [3]float64{8, 2, 5}, *j.Point)
	require.Equal(t, h.Label, j.Label)

	// Body mode names the body; edge mode finds no edge there but still has the point.
	s.SetPickMode(session.PickBody)
	_ = s.Frame()
	h, ok = s.HoverInfo()
	require.True(t, ok)
	require.Equal(t, "box", h.Label)
	s.SetPickMode(session.PickEdge)
	_ = s.Frame()
	h, ok = s.HoverInfo()
	require.True(t, ok)
	require.True(t, h.HasPoint)
	require.False(t, h.HasItem)
	require.Equal(t, "", h.Label)

	// Off the box: no point, no item, no readout, and no JSON.
	hoverAtPixel(s, 4, 4)
	_, ok = s.HoverInfo()
	require.False(t, ok)
	require.Equal(t, "", s.HoverJSON())

	hoverAtPixel(s, 192, 48)
	s.PointerLeave()
	_ = s.Frame()
	_, ok = s.HoverInfo()
	require.False(t, ok)

	// A pressed button is a drag in the making: the readout clears.
	hoverAtPixel(s, 192, 48)
	s.Pointer(mouseEv(session.PointerDown, 1, 192, 48))
	_, ok = s.HoverInfo()
	require.False(t, ok)
}

// TestHoverFollowsCamera catches a readout that goes stale when the view moves
// under a resting cursor: after the zoom key, the pixel's point is read again
// and lies on the top face (z = 5) at a different place that still projects to
// the same pixel.
func TestHoverFollowsCamera(t *testing.T) {
	s := boxTopDown(t)
	hoverAtPixel(s, 192, 48)
	before, ok := s.HoverInfo()
	require.True(t, ok)

	require.True(t, s.Key(session.KeyEvent{Key: "+", Mods: noMods}))
	_ = s.Frame()
	after, ok := s.HoverInfo()
	require.True(t, ok)
	require.NotEqual(t, before.Point, after.Point)
	require.Equal(t, 5.0, after.Point.Z)
	x, y, _, ok := s.Camera().ToPixel(after.Point, s.Viewport())
	require.True(t, ok)
	require.InDelta(t, 192, x, vtest.Bound(256, 16))
	require.InDelta(t, 48, y, vtest.Bound(256, 16))
}
