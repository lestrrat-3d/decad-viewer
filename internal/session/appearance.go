package session

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
)

var displayNames = [...]string{
	drawlist.DisplayShadedEdges: "shaded-edges",
	drawlist.DisplayShaded:      "shaded",
	drawlist.DisplayWireframe:   "wireframe",
	drawlist.DisplayHiddenLine:  "hidden-line",
}

// DisplayName returns the name of a display mode as the page shows it.
func DisplayName(m drawlist.DisplayMode) string {
	if int(m) < len(displayNames) {
		return displayNames[m]
	}
	return displayNames[drawlist.DisplayShadedEdges]
}

// SetDisplay sets how bodies are drawn.
func (s *Session) SetDisplay(m drawlist.DisplayMode) {
	if int(m) < drawlist.NumDisplayModes {
		s.display = m
	}
}

// Display returns the display mode.
func (s *Session) Display() drawlist.DisplayMode { return s.display }

// CycleDisplay moves to the next display mode.
func (s *Session) CycleDisplay() {
	s.display = drawlist.DisplayMode((int(s.display) + 1) % drawlist.NumDisplayModes)
}

// SetBackground sets the clear colour.
func (s *Session) SetBackground(c [4]float32) { s.background = c }

// Background returns the clear colour.
func (s *Session) Background() [4]float32 { return s.background }

// SetVisible shows or hides body i. A body that is hidden is not picked, and a
// pick mode that selects it cannot hit it. An index out of range is ignored.
func (s *Session) SetVisible(i int, visible bool) {
	if i < 0 || i >= len(s.bodies) {
		return
	}
	s.bodies[i].Visible = visible
	s.hasHover = false
	s.hoverDirty = s.hoverValid
}

// SetColor sets the surface colour of body i. An index out of range is ignored.
func (s *Session) SetColor(i int, c [4]float32) {
	if i >= 0 && i < len(s.bodies) {
		s.bodies[i].Color = c
	}
}

// Isolate shows body i alone.
func (s *Session) Isolate(i int) {
	for j := range s.bodies {
		s.bodies[j].Visible = j == i
	}
	s.hasHover = false
	s.hoverDirty = s.hoverValid
}

// ShowAll shows every body.
func (s *Session) ShowAll() {
	for j := range s.bodies {
		s.bodies[j].Visible = true
	}
}

// Remove deletes body i and every selection item that names a body at or
// after it is renumbered or dropped. The camera does not change. An index out
// of range is ignored.
func (s *Session) Remove(i int) {
	if i < 0 || i >= len(s.bodies) {
		return
	}
	s.bodies = slices.Delete(s.bodies, i, i+1)
	var kept []Selection
	for _, sel := range s.selection {
		switch {
		case sel.Body == i:
		case sel.Body > i:
			sel.Body--
			kept = append(kept, sel)
		default:
			kept = append(kept, sel)
		}
	}
	s.selection = kept
	s.measure.clearPoints()
	s.hasHover, s.hasLast = false, false
	s.rebuild()
	if len(s.bodies) > 0 {
		s.sc.Bounds = s.allBounds()
		s.section.fit(s.restBounds())
		s.sc.SetCamera(s.sc.Camera)
	}
}

// ParseHexColor parses #rrggbb to an opaque colour.
func ParseHexColor(text string) ([4]float32, error) {
	if len(text) != 7 || text[0] != '#' {
		return [4]float32{}, fmt.Errorf("%w: colour %q is not #rrggbb", ErrCommand, text)
	}
	var out [4]float32
	for c := range 3 {
		v, err := strconv.ParseUint(text[1+2*c:3+2*c], 16, 8)
		if err != nil {
			return [4]float32{}, fmt.Errorf("%w: colour %q is not #rrggbb", ErrCommand, text)
		}
		out[c] = float32(v) / 255
	}
	out[3] = 1
	return out, nil
}

// HexColor formats an opaque colour as #rrggbb, rounding each channel.
func HexColor(c [4]float32) string {
	b := func(v float32) int { return int(max(0, min(255, v*255+0.5))) }
	return fmt.Sprintf("#%02x%02x%02x", b(c[0]), b(c[1]), b(c[2]))
}

// bodyArg parses "<index> <rest>" for the body commands.
func (s *Session) bodyArg(arg string, wantRest bool) (int, string, error) {
	fields := strings.Fields(arg)
	if len(fields) == 0 || (wantRest && len(fields) != 2) || (!wantRest && len(fields) != 1) {
		return 0, "", fmt.Errorf("%w: want a body index%s, got %q", ErrCommand, map[bool]string{true: " and a value"}[wantRest], arg)
	}
	i, err := strconv.Atoi(fields[0])
	if err != nil || i < 0 || i >= len(s.bodies) {
		return 0, "", fmt.Errorf("%w: no body %q", ErrCommand, fields[0])
	}
	rest := ""
	if wantRest {
		rest = fields[1]
	}
	return i, rest, nil
}
