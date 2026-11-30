package session_test

import (
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
	"github.com/lestrrat-3d/decad-viewer/internal/session"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// twoBodies returns a top-down session holding the box and the plate: the box
// spans (0,0,0) to (20,10,5), the plate (0,0,0) to (40,30,4).
func twoBodies(t testing.TB) *session.Session {
	t.Helper()
	s := newBoxSession(t)
	require.NoError(t, s.Add(t.Context(), decodeFixture(t, "plate-hole"), []string{"plate"}))
	s.SetCamera(orthoTopDown())
	return s
}

func surfaceCalls(l drawlist.DrawList) []drawlist.Call { return l.Passes[0].Calls }

// TestAdd catches an add that replaces, drops the bounds of the first body or
// loses its appearance: both bodies are present with their names and palette
// colours, the scene bounds are the exact union, the camera targets its
// centre, and a selection made before the add survives it. Load replaces
// everything and clears the selection.
func TestAdd(t *testing.T) {
	s := newBoxSession(t)
	clickAt(t, s, r3.Vec{X: 10, Y: 5, Z: 5}, noMods)
	require.Len(t, s.Selection(), 1)
	require.NoError(t, s.Add(t.Context(), decodeFixture(t, "plate-hole"), []string{"plate"}))

	require.Equal(t, 2, s.NumBodies())
	require.Equal(t, []string{"box", "plate"}, []string{s.Bodies()[0].Name, s.Bodies()[1].Name})
	require.Equal(t, drawlist.SolidColor, s.Bodies()[0].Color)
	require.NotEqual(t, drawlist.SolidColor, s.Bodies()[1].Color)
	require.Equal(t, r3.Vec{X: 0, Y: 0, Z: 0}, s.Bounds().Min)
	require.Equal(t, r3.Vec{X: 40, Y: 30, Z: 5}, s.Bounds().Max)
	require.Equal(t, r3.Vec{X: 20, Y: 15, Z: 2.5}, s.Camera().Target)
	require.Len(t, s.Selection(), 1)

	require.NoError(t, s.Load(t.Context(), decodeFixture(t, "box"), nil))
	require.Equal(t, 1, s.NumBodies())
	require.Empty(t, s.Selection())
	require.Equal(t, "body 1", s.Bodies()[0].Name)

	s2 := twoBodies(t)
	before := s2.Camera()
	require.Error(t, s2.Add(t.Context(), nil, nil))
	require.Equal(t, 2, s2.NumBodies())
	require.Equal(t, before, s2.Camera())
}

// TestVisibility catches a hidden body that is still drawn or picked: over the
// overlap the click first meets the box (z = 5); with the box hidden it meets
// the plate (z = 4) and no call draws item 0; isolate and show-all restore.
func TestVisibility(t *testing.T) {
	s := twoBodies(t)
	click := func() session.Selection {
		clickPixel(s, 192, 32, noMods)
		return s.Selection()[0]
	}
	require.Equal(t, 0, click().Body)

	_, err := s.Command("body-visible", "0 0")
	require.NoError(t, err)
	require.Equal(t, 1, click().Body)
	for _, p := range s.Frame().Passes {
		for _, c := range p.Calls {
			require.Equal(t, 1, c.Item, "pass %s drew the hidden body", p.Name)
		}
	}

	_, err = s.Command("body-visible", "0 1")
	require.NoError(t, err)
	_, err = s.Command("isolate", "1")
	require.NoError(t, err)
	require.False(t, s.Bodies()[0].Visible)
	require.True(t, s.Bodies()[1].Visible)
	_, err = s.Command("show-all", "")
	require.NoError(t, err)
	require.True(t, s.Bodies()[0].Visible && s.Bodies()[1].Visible)

	for _, bad := range []string{"", "x 1", "5 1", "0 2", "0"} {
		_, err = s.Command("body-visible", bad)
		require.ErrorIs(t, err, session.ErrCommand, "%q", bad)
	}
}

// TestColourAndBackground catches colours applied to the wrong body or lost: the
// body-color command sets the surface uniform of that body alone, the
// background command sets the clear colour exactly, and bad colours are
// refused.
func TestColourAndBackground(t *testing.T) {
	s := twoBodies(t)
	_, err := s.Command("body-color", "1 #ff0000")
	require.NoError(t, err)
	_, err = s.Command("background", "#ffffff")
	require.NoError(t, err)
	l := s.Frame()
	calls := surfaceCalls(l)
	require.Len(t, calls, 2)
	require.Equal(t, drawlist.SolidColor, calls[0].Uniforms.Color)
	require.Equal(t, [4]float32{1, 0, 0, 1}, calls[1].Uniforms.Color)
	require.Equal(t, [4]float32{1, 1, 1, 1}, l.ClearColor)

	for _, bad := range []string{"#fff", "ff0000", "#gg0000", "#ff00000"} {
		_, err = s.Command("background", bad)
		require.ErrorIs(t, err, session.ErrCommand, "%q", bad)
	}
	_, err = s.Command("body-color", "0 zz")
	require.ErrorIs(t, err, session.ErrCommand)

	c, err := session.ParseHexColor("#102040")
	require.NoError(t, err)
	require.Equal(t, "#102040", session.HexColor(c))
	require.Equal(t, "#102040", session.HexColor(drawlist.ClearColor))
}

// TestDisplayModes catches a mode that is not applied or a cycle that skips
// one: the key m visits shaded-edges, shaded, wireframe and hidden-line in
// order and the frame's passes follow the mode.
func TestDisplayModes(t *testing.T) {
	s := twoBodies(t)
	type shape struct{ surfaces, edges int }
	want := map[string]shape{
		"shaded-edges": {2, 2}, "shaded": {2, 0}, "wireframe": {0, 2}, "hidden-line": {2, 2},
	}
	order := []string{"shaded-edges", "shaded", "wireframe", "hidden-line", "shaded-edges"}
	for i, name := range order {
		require.Equal(t, name, s.State().Display)
		l := s.Frame()
		require.Equal(t, want[name], shape{len(l.Passes[0].Calls), len(l.Passes[1].Calls)}, name)
		if i+1 < len(order) {
			require.True(t, s.Key(session.KeyEvent{Key: "m", Mods: noMods}))
		}
	}
	_, err := s.Command("display", "wireframe")
	require.NoError(t, err)
	require.Equal(t, drawlist.DisplayWireframe, s.Display())
	_, err = s.Command("display", "nope")
	require.ErrorIs(t, err, session.ErrCommand)
}

// TestRemove catches a removal that leaves selection items on the wrong body:
// with the box and the plate each selected, removing the box drops its item and
// renumbers the plate's to body 0, and only the plate remains to draw.
func TestRemove(t *testing.T) {
	s := twoBodies(t)
	s.SetCamera(s.Camera())
	clickPixel(s, 192, 32, noMods) // the box, nearer
	s.SetVisible(0, false)
	clickPixel(s, 192, 32, session.Mods{Shift: true, Ctrl: false, Alt: false, Meta: false}) // the plate
	s.SetVisible(0, true)
	require.Len(t, s.Selection(), 2)
	require.Equal(t, []int{0, 1}, []int{s.Selection()[0].Body, s.Selection()[1].Body})

	_, err := s.Command("remove-body", "0")
	require.NoError(t, err)
	require.Equal(t, 1, s.NumBodies())
	require.Equal(t, "plate", s.Bodies()[0].Name)
	require.Equal(t, []session.Selection{{Kind: session.KindFace, Body: 0, Index: s.Selection()[0].Index}}, s.Selection())
	for _, p := range s.Frame().Passes {
		for _, c := range p.Calls {
			require.Equal(t, 0, c.Item)
		}
	}
	require.Equal(t, r3.Vec{X: 40, Y: 30, Z: 4}, s.Bounds().Max)

	_, err = s.Command("remove-body", "3")
	require.ErrorIs(t, err, session.ErrCommand)
}
