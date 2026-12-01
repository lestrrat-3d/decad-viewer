package session_test

import (
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
	"github.com/lestrrat-3d/decad-viewer/internal/meshprep"
	"github.com/lestrrat-3d/decad-viewer/internal/session"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// coord returns coordinate axis of output vertex v of the mesh in world mm.
func coord(m *meshprep.Mesh, v uint32, axis int) float64 {
	return float64(m.Positions[3*int(v)+axis]) + [3]float64{m.Origin.X, m.Origin.Y, m.Origin.Z}[axis]
}

// faceOnPlane returns the face id of the triangles that lie in the plane
// coordinate axis = value, read from the mesh's own positions, and their
// triangle numbers. It fails unless there is at least one and they share a face.
func faceOnPlane(t testing.TB, m *meshprep.Mesh, axis int, value float64) (int, []int) {
	t.Helper()
	var tris []int
	face := -1
	for tri := range len(m.Indices) / 3 {
		on := true
		for k := range 3 {
			on = on && coord(m, m.Indices[3*tri+k], axis) == value
		}
		if !on {
			continue
		}
		tris = append(tris, tri)
		if face < 0 {
			face = int(m.TriFace[tri])
		}
		require.Equal(t, face, int(m.TriFace[tri]), "triangles of one plane are in several faces")
	}
	require.NotEmpty(t, tris)
	return face, tris
}

// clickAt sends a plain mouse click at the pixel the world point projects to.
func clickAt(t testing.TB, s *session.Session, p r3.Vec, m session.Mods) bool {
	t.Helper()
	x, y, _, ok := s.Camera().ToPixel(p, s.Viewport())
	require.True(t, ok)
	return clickPixel(s, x, y, m)
}

func clickPixel(s *session.Session, x, y float64, m session.Mods) bool {
	down := session.PointerEvent{Kind: session.PointerDown, ID: 1, Touch: false, X: x, Y: y, Button: 0, Mods: m}
	up := session.PointerEvent{Kind: session.PointerUp, ID: 1, Touch: false, X: x, Y: y, Button: 0, Mods: m}
	s.Pointer(down)
	return s.Pointer(up)
}

var ctrlMods = session.Mods{Shift: false, Ctrl: true, Alt: false, Meta: false}

// TestClickSelectsFace catches a click that selects the wrong face or the
// wrong body: in the default view of the box, clicks on the front, right and
// top face centres select the face whose triangles lie in y = 0, x = 20 and
// z = 5, and the last pick names a triangle of that plane.
func TestClickSelectsFace(t *testing.T) {
	s := newBoxSession(t)
	m := s.Bodies()[0].Mesh
	cases := []struct {
		name   string
		point  r3.Vec
		axis   int
		plane  float64
		expect int
	}{
		{"front", r3.Vec{X: 10, Y: 0, Z: 2.5}, 1, 0, 0},
		{"right", r3.Vec{X: 20, Y: 5, Z: 2.5}, 0, 20, 0},
		{"top", r3.Vec{X: 10, Y: 5, Z: 5}, 2, 5, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			face, tris := faceOnPlane(t, m, c.axis, c.plane)
			require.True(t, clickAt(t, s, c.point, noMods))
			require.Equal(t, []session.Selection{{Kind: session.KindFace, Body: 0, Index: face}}, s.Selection())
			last, ok := s.LastPick()
			require.True(t, ok)
			require.Equal(t, 0, last.Body)
			require.Contains(t, tris, last.Triangle)
		})
	}
	// Clicking the same face again changes nothing and reports no change.
	require.False(t, clickAt(t, s, r3.Vec{X: 10, Y: 5, Z: 5}, noMods))
}

// TestClickSelectsEdge catches edges that cannot be picked or are picked as
// faces: in auto mode a click two pixels from the projected midpoint of the
// bottom front edge selects that edge's chain, whose segment runs from (0,0,0)
// to (20,0,0); in face mode the same click selects a face, and in body mode the
// body.
func TestClickSelectsEdge(t *testing.T) {
	s := newBoxSession(t)
	m := s.Bodies()[0].Mesh
	x, y, _, ok := s.Camera().ToPixel(r3.Vec{X: 10, Y: 0, Z: 0}, s.Viewport())
	require.True(t, ok)

	require.True(t, clickPixel(s, x, y+2, noMods))
	sel := s.Selection()
	require.Len(t, sel, 1)
	require.Equal(t, session.KindEdge, sel[0].Kind)
	found := false
	for k, c := range m.EdgeChain {
		if int(c) != sel[0].Index {
			continue
		}
		found = true
		a := r3.Vec{X: coordSeg(m, k, 0), Y: coordSeg(m, k, 1), Z: coordSeg(m, k, 2)}
		b := r3.Vec{X: coordSeg(m, k, 3), Y: coordSeg(m, k, 4), Z: coordSeg(m, k, 5)}
		require.ElementsMatch(t, []r3.Vec{{X: 0, Y: 0, Z: 0}, {X: 20, Y: 0, Z: 0}}, []r3.Vec{a, b})
	}
	require.True(t, found)

	s.SetPickMode(session.PickFace)
	require.True(t, clickPixel(s, x, y-6, noMods))
	require.Equal(t, session.KindFace, s.Selection()[0].Kind)

	s.SetPickMode(session.PickBody)
	require.True(t, clickPixel(s, x, y-6, noMods))
	require.Equal(t, []session.Selection{{Kind: session.KindBody, Body: 0, Index: 0}}, s.Selection())
}

// coordSeg returns component c (0 to 5: a then b endpoint) of edge segment k in world mm.
func coordSeg(m *meshprep.Mesh, k, c int) float64 {
	return float64(m.EdgeSegments[6*k+c]) + [3]float64{m.Origin.X, m.Origin.Y, m.Origin.Z}[c%3]
}

// TestSelectionToggle catches multi-select that replaces, a click on nothing
// that fails to clear, and a modified click on nothing that clears: ctrl-click
// adds and removes, an empty click clears, ctrl on empty keeps, and Escape clears.
func TestSelectionToggle(t *testing.T) {
	s := newBoxSession(t)
	front := r3.Vec{X: 10, Y: 0, Z: 2.5}
	top := r3.Vec{X: 10, Y: 5, Z: 5}
	clickAt(t, s, front, noMods)
	require.True(t, clickAt(t, s, top, ctrlMods))
	require.Len(t, s.Selection(), 2)
	require.True(t, clickAt(t, s, front, ctrlMods))
	require.Len(t, s.Selection(), 1)

	require.False(t, clickPixel(s, 1, 1, ctrlMods), "ctrl-click on nothing keeps the selection")
	require.Len(t, s.Selection(), 1)
	require.True(t, clickPixel(s, 1, 1, noMods))
	require.Empty(t, s.Selection())

	clickAt(t, s, top, noMods)
	require.True(t, s.Key(session.KeyEvent{Key: "Escape", Mods: noMods}))
	require.Empty(t, s.Selection())
}

// TestDragIsNotAClick catches a drag, and a pinch's last finger, selecting:
// moving more than the slop between down and up orbits and selects nothing,
// and a two-finger gesture ends without a tap.
func TestDragIsNotAClick(t *testing.T) {
	s := newBoxSession(t)
	x, y, _, _ := s.Camera().ToPixel(r3.Vec{X: 10, Y: 5, Z: 5}, s.Viewport())
	s.Pointer(mouseEv(session.PointerDown, 1, x, y))
	s.Pointer(mouseEv(session.PointerMove, 1, x+9, y))
	require.False(t, s.Pointer(mouseEv(session.PointerUp, 1, x, y)))
	require.Empty(t, s.Selection())

	s = newBoxSession(t)
	x, y, _, _ = s.Camera().ToPixel(r3.Vec{X: 10, Y: 5, Z: 5}, s.Viewport())
	s.Pointer(fingerEv(session.PointerDown, 1, x, y))
	s.Pointer(fingerEv(session.PointerDown, 2, x+40, y))
	s.Pointer(fingerEv(session.PointerUp, 2, x+40, y))
	require.False(t, s.Pointer(fingerEv(session.PointerUp, 1, x, y)))
	require.Empty(t, s.Selection())

	// A tap with one finger selects.
	s.Pointer(fingerEv(session.PointerDown, 3, x, y))
	require.True(t, s.Pointer(fingerEv(session.PointerUp, 3, x, y)))
	require.Len(t, s.Selection(), 1)
}

// TestHover catches a hover that selects, never clears, or lags: moving the
// cursor over the top face hovers it after the next frame, leaving clears it,
// and the selection stays empty.
func TestHover(t *testing.T) {
	s := newBoxSession(t)
	face, _ := faceOnPlane(t, s.Bodies()[0].Mesh, 2, 5)
	x, y, _, _ := s.Camera().ToPixel(r3.Vec{X: 10, Y: 5, Z: 5}, s.Viewport())
	require.True(t, s.Pointer(mouseEv(session.PointerMove, 1, x, y)))
	_ = s.Frame()
	h, ok := s.Hover()
	require.True(t, ok)
	require.Equal(t, session.Selection{Kind: session.KindFace, Body: 0, Index: face}, h)
	require.Empty(t, s.Selection())

	s.PointerLeave()
	_ = s.Frame()
	_, ok = s.Hover()
	require.False(t, ok)

	require.True(t, s.Pointer(mouseEv(session.PointerMove, 1, 1, 1)))
	_ = s.Frame()
	_, ok = s.Hover()
	require.False(t, ok)
}

// overlayCalls returns the calls of the overlay pass.
func overlayCalls(t testing.TB, l drawlist.DrawList) []drawlist.Call {
	t.Helper()
	require.Equal(t, drawlist.PassOverlays, l.Passes[len(l.Passes)-1].Name)
	return l.Passes[len(l.Passes)-1].Calls
}

// TestHighlightOverlays catches a selection that is not drawn, drawn twice, or
// drawn with the wrong triangles: a selected top face is one overlay call over
// its two triangles (6 indices), a hovered other face adds one more, and
// hovering the selected face adds none; a selected edge is one thick-line call
// with six vertices per segment.
func TestHighlightOverlays(t *testing.T) {
	s := newBoxSession(t)
	require.Empty(t, overlayCalls(t, s.Frame()))

	clickAt(t, s, r3.Vec{X: 10, Y: 5, Z: 5}, noMods)
	calls := overlayCalls(t, s.Frame())
	require.Len(t, calls, 1)
	require.True(t, calls[0].State.Overlay)
	require.Equal(t, drawlist.Triangles, calls[0].Mode)
	require.Equal(t, 6, calls[0].Count)
	require.Equal(t, drawlist.SelectColor, calls[0].Uniforms.Color)

	x, y, _, _ := s.Camera().ToPixel(r3.Vec{X: 10, Y: 0, Z: 2.5}, s.Viewport())
	s.Pointer(mouseEv(session.PointerMove, 1, x, y))
	calls = overlayCalls(t, s.Frame())
	require.Len(t, calls, 2)
	require.Equal(t, drawlist.HoverColor, calls[0].Uniforms.Color)

	x, y, _, _ = s.Camera().ToPixel(r3.Vec{X: 10, Y: 5, Z: 5}, s.Viewport())
	s.Pointer(mouseEv(session.PointerMove, 1, x, y))
	require.Len(t, overlayCalls(t, s.Frame()), 1)

	s.PointerLeave()
	ex, ey, _, _ := s.Camera().ToPixel(r3.Vec{X: 10, Y: 0, Z: 0}, s.Viewport())
	clickPixel(s, ex, ey+2, noMods)
	calls = overlayCalls(t, s.Frame())
	require.Len(t, calls, 1)
	require.Equal(t, drawlist.TriangleList, calls[0].Mode)
	require.Equal(t, drawlist.ProgramThickLine, calls[0].State.Program)
	require.Equal(t, 6, calls[0].Count) // a box edge is one segment
}

// TestFitSelection catches a fit that ignores the selection: after selecting
// the top face, key z centres the camera on the face, whose bounds centre is
// (10, 5, 5); with nothing selected it fits the whole scene.
func TestFitSelection(t *testing.T) {
	s := newBoxSession(t)
	clickAt(t, s, r3.Vec{X: 10, Y: 5, Z: 5}, noMods)
	require.True(t, s.Key(session.KeyEvent{Key: "z", Mods: noMods}))
	require.Equal(t, r3.Vec{X: 10, Y: 5, Z: 5}, s.Camera().Target)

	_, err := s.Command("clear-selection", "")
	require.NoError(t, err)
	_, err = s.Command("fit-selection", "")
	require.NoError(t, err)
	require.Equal(t, r3.Vec{X: 10, Y: 5, Z: 2.5}, s.Camera().Target)
}

// TestSelectionState catches a selection missing from the page state, a
// deselect that removes the wrong item, and a load that keeps a stale
// selection.
func TestSelectionState(t *testing.T) {
	s := newBoxSession(t)
	clickAt(t, s, r3.Vec{X: 10, Y: 0, Z: 2.5}, noMods)
	clickAt(t, s, r3.Vec{X: 10, Y: 5, Z: 5}, ctrlMods)
	st := s.State()
	require.Len(t, st.Selection, 2)
	require.Equal(t, "face", st.Selection[0].Kind)
	require.Equal(t, "box: face "+itoa(st.Selection[0].Index+1)+" (plane)", st.Selection[0].Label)

	_, err := s.Command("deselect", "0")
	require.NoError(t, err)
	require.Len(t, s.Selection(), 1)
	_, err = s.Command("deselect", "5")
	require.ErrorIs(t, err, session.ErrCommand)

	_, err = s.Command("pickmode", "edge")
	require.NoError(t, err)
	require.Equal(t, "edge", s.State().PickMode)
	_, err = s.Command("pickmode", "nope")
	require.ErrorIs(t, err, session.ErrCommand)

	require.NoError(t, s.Load(t.Context(), decodeFixture(t, "plate-hole"), nil))
	require.Empty(t, s.Selection())
	_, ok := s.LastPick()
	require.False(t, ok)
}

func itoa(i int) string { return string(rune('0' + i)) }
