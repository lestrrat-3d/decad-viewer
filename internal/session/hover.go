package session

import (
	"encoding/json"

	"github.com/lestrrat-3d/r3"
)

// HoverInfo is what the cursor is over, as of the last Frame.
type HoverInfo struct {
	// Point is the surface point under the cursor in world mm, where bodies
	// are drawn (an exploded body's point is displaced with it). HasPoint is
	// false when the ray meets no visible surface.
	Point    r3.Vec
	HasPoint bool
	// Item is the body, face or edge the pick mode names under the cursor.
	Item    Selection
	HasItem bool
	// Label names Item: the body, and for a face or an edge its number.
	Label string
}

// HoverInfo returns what the cursor was over when the last frame was built. It
// does no picking: Frame resolves the hover once, and this reads the result.
// The second result is false while the cursor is off the canvas, while a
// pointer is down, and after a change that cleared the hover until the next
// Frame resolves it.
func (s *Session) HoverInfo() (HoverInfo, bool) {
	if !s.hoverValid || s.hoverDirty || len(s.in.down) > 0 {
		return HoverInfo{Point: r3.Vec{X: 0, Y: 0, Z: 0}, HasPoint: false, Item: Selection{Kind: KindBody, Body: 0, Index: 0}, HasItem: false, Label: ""}, false
	}
	h := HoverInfo{Point: s.hoverPoint, HasPoint: s.hoverHasPoint, Item: s.hover, HasItem: s.hasHover, Label: ""}
	if s.hasHover {
		h.Label = s.label(s.hover)
	}
	return h, h.HasPoint || h.HasItem
}

// HoverJSON returns HoverInfo for the page as {"point": [x, y, z] or null,
// "label": text}, or the empty string when there is nothing under the cursor.
func (s *Session) HoverJSON() string {
	h, ok := s.HoverInfo()
	if !ok {
		return ""
	}
	out := struct {
		Point *[3]float64 `json:"point"`
		Label string      `json:"label"`
	}{nil, h.Label}
	if h.HasPoint {
		out.Point = &[3]float64{h.Point.X, h.Point.Y, h.Point.Z}
	}
	text, err := json.Marshal(out)
	if err != nil {
		return ""
	}
	return string(text)
}
