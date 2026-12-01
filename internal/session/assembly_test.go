package session_test

import (
	"bytes"
	"testing"

	"github.com/lestrrat-3d/decad-viewer/internal/fixture"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
	"github.com/lestrrat-3d/decad-viewer/internal/scene"
	"github.com/lestrrat-3d/decad-viewer/internal/session"
	"github.com/stretchr/testify/require"
)

// assemblySession returns a session that has loaded the assembly fixture.
func assemblySession(t testing.TB) *session.Session {
	t.Helper()
	bodies, err := load.Decode(t.Context(), bytes.NewReader(fixture.AssemblySTEP(t)), load.DefaultLimits())
	require.NoError(t, err)
	s := session.New()
	s.SetViewport(scene.Viewport{Width: 256, Height: 128})
	require.NoError(t, s.Load(t.Context(), bodies, []string{"assembly.step"}))
	return s
}

// TestAssemblyAppearance catches part names replaced by the file name, colours
// the file states replaced by the palette, and bounds that ignore placement:
// the file's names and colours are shown, the part with no colour takes a
// palette colour that no other body has, and the scene bounds are the placed
// union.
func TestAssemblyAppearance(t *testing.T) {
	s := assemblySession(t)
	items := fixture.AssemblyItems(t)
	require.Equal(t, len(items), s.NumBodies())
	seen := map[string]struct{}{}
	for i, it := range items {
		b := s.Bodies()[i]
		require.Equal(t, it.Name, b.Name)
		require.True(t, b.Visible)
		if it.Color != nil {
			require.Equal(t, "#"+hexByte(it.Color.R)+hexByte(it.Color.G)+hexByte(it.Color.B), session.HexColor(b.Color))
		}
		seen[session.HexColor(b.Color)] = struct{}{}
	}
	require.Len(t, seen, 3, "plate, blocks and cone have three distinct colours")

	lo, hi := fixture.AssemblyBounds(items)
	require.InDelta(t, lo.X, s.Bounds().Min.X, fixture.STEPToleranceMM)
	require.InDelta(t, lo.Y, s.Bounds().Min.Y, fixture.STEPToleranceMM)
	require.InDelta(t, lo.Z, s.Bounds().Min.Z, fixture.STEPToleranceMM)
	require.InDelta(t, hi.X, s.Bounds().Max.X, fixture.STEPToleranceMM)
	require.InDelta(t, hi.Y, s.Bounds().Max.Y, fixture.STEPToleranceMM)
	require.InDelta(t, hi.Z, s.Bounds().Max.Z, fixture.STEPToleranceMM)
}

func hexByte(v uint8) string {
	const digits = "0123456789abcdef"
	return string([]byte{digits[v>>4], digits[v&15]})
}

// TestAssemblyUndoAndView catches the file's colours and names missing from
// undo and the saved view: a colour edit undoes to the file's colour, and a
// saved view restores onto a reloaded assembly by part name with no warning.
func TestAssemblyUndoAndView(t *testing.T) {
	s := assemblySession(t)
	fileColour := session.HexColor(s.Bodies()[0].Color)
	require.Equal(t, "#c83c3c", fileColour)

	cmd(t, s, "body-color", "0 #112233")
	cmd(t, s, "body-visible", "3 0")
	data, err := s.SaveView()
	require.NoError(t, err)
	require.Contains(t, string(data), `"name": "cone-standing"`)

	require.True(t, s.Undo())
	require.True(t, s.Bodies()[3].Visible)
	require.True(t, s.Undo())
	require.Equal(t, fileColour, session.HexColor(s.Bodies()[0].Color))
	require.True(t, s.Redo())
	require.Equal(t, "#112233", session.HexColor(s.Bodies()[0].Color))

	fresh := assemblySession(t)
	warnings, err := fresh.RestoreView(data)
	require.NoError(t, err)
	require.Empty(t, warnings)
	require.Equal(t, "#112233", session.HexColor(fresh.Bodies()[0].Color))
	require.False(t, fresh.Bodies()[3].Visible)
	require.True(t, fresh.Bodies()[1].Visible)
}

// TestAssemblyExplode catches an exploded view that needs a single-file scene:
// an assembly has the four bodies the view needs, so a factor of 1 is active
// and moves the bounds beyond the assembled ones.
func TestAssemblyExplode(t *testing.T) {
	s := assemblySession(t)
	home := s.Bounds()
	cmd(t, s, "explode", "1")
	require.True(t, s.State().Explode.Active)
	require.Less(t, s.Bounds().Min.X, home.Min.X)
	require.Greater(t, s.Bounds().Max.X, home.Max.X)
}
