package session_test

import (
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
	"github.com/lestrrat-3d/decad-viewer/internal/session"
	"github.com/stretchr/testify/require"
)

// The section commands the tests repeat.
const (
	cmdSection       = "section"
	cmdSectionAxis   = "section-axis"
	cmdSectionOffset = "section-offset"
)

// stencilCalls counts the surface-pass calls that use the stencil buffer.
func stencilCalls(l drawlist.DrawList) int {
	n := 0
	for _, c := range l.Passes[0].Calls {
		if c.State.Stencil != drawlist.StencilNone {
			n++
		}
	}
	return n
}

// TestSectionCommands catches commands that do not reach the plane or accept
// bad input: axis z puts the plane at the middle of the box (2.5), the offset
// clamps to the bounds, flip toggles, and the state reports it all.
func TestSectionCommands(t *testing.T) {
	s := boxTopDown(t)
	require.Zero(t, stencilCalls(s.Frame()))

	for _, c := range [][2]string{{cmdSectionAxis, "z"}, {cmdSection, "on"}} {
		_, err := s.Command(c[0], c[1])
		require.NoError(t, err)
	}
	require.Equal(t, session.SectionInfo{On: true, Axis: "z", Offset: 2.5, Min: 0, Max: 5, Flip: false}, s.State().Section)
	require.Equal(t, 3, stencilCalls(s.Frame()))

	_, err := s.Command(cmdSectionOffset, "4")
	require.NoError(t, err)
	require.Equal(t, 4.0, s.State().Section.Offset)
	_, err = s.Command(cmdSectionOffset, "99")
	require.NoError(t, err)
	require.Equal(t, 5.0, s.State().Section.Offset)
	_, err = s.Command(cmdSectionOffset, "-99")
	require.NoError(t, err)
	require.Equal(t, 0.0, s.State().Section.Offset)

	_, err = s.Command("section-flip", "")
	require.NoError(t, err)
	require.True(t, s.State().Section.Flip)

	for _, bad := range [][2]string{{cmdSection, "maybe"}, {cmdSectionAxis, "w"}, {cmdSectionOffset, "NaN"}, {cmdSectionOffset, "x"}} {
		_, err = s.Command(bad[0], bad[1])
		require.ErrorIs(t, err, session.ErrCommand, "%v", bad)
	}

	_, err = s.Command(cmdSectionAxis, "x")
	require.NoError(t, err)
	require.Equal(t, 10.0, s.State().Section.Offset, "a new axis starts at the middle")
	require.True(t, s.Key(session.KeyEvent{Key: "c", Mods: noMods}))
	require.False(t, s.State().Section.On)
	require.Zero(t, stencilCalls(s.Frame()))
}

// TestSectionDrawSides catches the kept side being wrong: keeping z <= 2.5 puts
// the plane normal at -Z with D = -2.5, flipping puts it at +Z with D = 2.5, so
// the clip uniform of the box (origin z = 2.5) flips sign and is zero at the
// middle.
func TestSectionDrawSides(t *testing.T) {
	s := boxTopDown(t)
	for _, c := range [][2]string{{cmdSectionAxis, "z"}, {cmdSection, "on"}, {cmdSectionOffset, "1.5"}} {
		_, err := s.Command(c[0], c[1])
		require.NoError(t, err)
	}
	require.Equal(t, [4]float32{0, 0, -1, 1}, s.Frame().Passes[0].Calls[0].Uniforms.Clip)
	_, err := s.Command("section-flip", "")
	require.NoError(t, err)
	require.Equal(t, [4]float32{0, 0, 1, -1}, s.Frame().Passes[0].Calls[0].Uniforms.Clip)
}

// TestSectionPicking catches clicks that select what is cut away or the cut
// surface: with z <= 2.5 kept, a click at world (8, 4) in the top-down view
// meets the box's inside from behind the cap and selects nothing; flipped, the
// top face is kept and is selected.
func TestSectionPicking(t *testing.T) {
	s := boxTopDown(t)
	clickPixel(s, 192, 32, noMods)
	require.Len(t, s.Selection(), 1, "without a section the top face is picked")

	for _, c := range [][2]string{{cmdSectionAxis, "z"}, {cmdSection, "on"}} {
		_, err := s.Command(c[0], c[1])
		require.NoError(t, err)
	}
	clickPixel(s, 192, 32, noMods)
	require.Empty(t, s.Selection(), "the click lands on the cap")

	_, err := s.Command("section-flip", "")
	require.NoError(t, err)
	clickPixel(s, 192, 32, noMods)
	require.Len(t, s.Selection(), 1)
	require.Equal(t, session.KindFace, s.Selection()[0].Kind)
}

// TestSectionSheet catches a sheet being capped: a sectioned sheet has no
// stencil or cap calls, only its clipped surface.
func TestSectionSheet(t *testing.T) {
	s := session.New()
	s.SetViewport(boxTopDown(t).Viewport())
	require.NoError(t, s.Load(t.Context(), decodeFixture(t, "sheet-open"), nil))
	s.SetCamera(orthoTopDown())
	for _, c := range [][2]string{{cmdSectionAxis, "z"}, {cmdSection, "on"}, {cmdSectionOffset, "4"}} {
		_, err := s.Command(c[0], c[1])
		require.NoError(t, err)
	}
	require.Zero(t, stencilCalls(s.Frame()))
}

// TestStateBeforeLoad catches a page state that cannot be written before anything
// is loaded: the section offset is not set yet and must not reach the JSON as NaN.
func TestStateBeforeLoad(t *testing.T) {
	text, err := session.New().StateJSON()
	require.NoError(t, err)
	require.JSONEq(t, `{"bodies":[],"projection":"persp","pickMode":"auto","display":"shaded-edges",`+
		`"background":"#102040","selection":[],"section":{"on":false,"axis":"x","offset":0,"min":0,"max":0,"flip":false},`+
		`"sectionPlanes":{"current":0,"max":6,"planes":[{"axis":"x","offset":0,"min":0,"max":0,"flip":false,"animate":false}]},`+
		`"sectionReadings":[],`+
		`"explode":{"active":false,"factor":0,"axis":"radial","max":4},`+
		`"measure":{"tool":"off","points":[],"density":1},"readouts":[],`+
		`"history":{"canUndo":false,"canRedo":false,"undo":"","redo":""}}`, text)
}
