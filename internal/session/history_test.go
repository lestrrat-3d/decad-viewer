package session_test

import (
	"strconv"
	"testing"
	"time"

	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
	"github.com/lestrrat-3d/decad-viewer/internal/session"
	"github.com/lestrrat-3d/r3"
	"github.com/stretchr/testify/require"
)

// counter is a part another feature could register: one integer.
type counter struct{ v int }

func (c *counter) Snapshot() any      { return c.v }
func (c *counter) Restore(snap any)   { c.v = snap.(int) }
func (c *counter) Same(a, b any) bool { return a.(int) == b.(int) }

// fakeClock is a settable clock.
type fakeClock struct{ t time.Time }

func (f *fakeClock) now() time.Time { return f.t }

func (f *fakeClock) advance(d time.Duration) { f.t = f.t.Add(d) }

func newClock(s *session.Session) *fakeClock {
	c := &fakeClock{t: time.Unix(1000, 0)}
	s.SetClock(c.now)
	return c
}

func cmd(t testing.TB, s *session.Session, name, arg string) {
	t.Helper()
	_, err := s.Command(name, arg)
	require.NoError(t, err)
}

func ctrl(key string) session.KeyEvent {
	return session.KeyEvent{Key: key, Mods: session.Mods{Shift: false, Ctrl: true, Alt: false, Meta: false}}
}

// TestHistoryStack catches a stack that mis-orders steps or leaks redo. With a
// registered counter part: three edits undo in reverse and redo forward, a new
// edit after an undo discards the redo steps, an edit that changes no tracked
// state records nothing, and undo and redo on empty stacks report false.
func TestHistoryStack(t *testing.T) {
	s := session.New()
	c := &counter{v: 0}
	require.NoError(t, s.TrackState("counter", c))
	inc := func(label string) { s.Recorded(label, "", func() { c.v++ }) }

	require.False(t, s.Undo())
	require.False(t, s.Redo())
	inc("a")
	inc("b")
	inc("c")
	s.Recorded("noop", "", func() {})
	require.Equal(t, 3, c.v)
	require.Equal(t, session.HistoryInfo{CanUndo: true, CanRedo: false, Undo: "c", Redo: ""}, s.State().History)

	require.True(t, s.Undo())
	require.Equal(t, 2, c.v)
	require.True(t, s.Undo())
	require.Equal(t, 1, c.v)
	require.Equal(t, session.HistoryInfo{CanUndo: true, CanRedo: true, Undo: "a", Redo: "b"}, s.State().History)
	require.True(t, s.Redo())
	require.Equal(t, 2, c.v)

	inc("d")
	require.Equal(t, 3, c.v)
	require.False(t, s.Redo(), "a new edit discards the redo steps")
	require.True(t, s.Undo())
	require.True(t, s.Undo())
	require.True(t, s.Undo())
	require.False(t, s.Undo())
	require.Equal(t, 0, c.v)
}

// TestHistoryRegistration catches a registration API that accepts a part it
// cannot restore: an empty name, a nil part and a repeated name are ErrTrack,
// and a part registered after a step leaves that step's state alone.
func TestHistoryRegistration(t *testing.T) {
	s := session.New()
	a := &counter{v: 0}
	require.NoError(t, s.TrackState("a", a))
	require.ErrorIs(t, s.TrackState("", &counter{v: 0}), session.ErrTrack)
	require.ErrorIs(t, s.TrackState("b", nil), session.ErrTrack)
	require.ErrorIs(t, s.TrackState("a", &counter{v: 0}), session.ErrTrack)

	s.Recorded("first", "", func() { a.v = 1 })
	b := &counter{v: 7}
	require.NoError(t, s.TrackState("b", b))
	s.Recorded("second", "", func() { a.v, b.v = 2, 8 })
	require.True(t, s.Undo())
	require.Equal(t, []int{1, 7}, []int{a.v, b.v})
	b.v = 9
	require.True(t, s.Undo())
	require.Equal(t, []int{0, 9}, []int{a.v, b.v}, "the first step knows nothing of part b")
}

// TestHistoryCoalesce catches a slider drag that makes a hundred undo steps, and
// two separate edits that merge: edits with one key inside the window are one
// step that undoes to the state before the first; after the window, or with
// another key between, a new step starts; an edit back to the start leaves
// no step.
func TestHistoryCoalesce(t *testing.T) {
	s := session.New()
	clock := newClock(s)
	c := &counter{v: 0}
	require.NoError(t, s.TrackState("counter", c))
	set := func(key string, v int) { s.Recorded("set", key, func() { c.v = v }) }

	set("k", 1)
	clock.advance(session.CoalesceWindow / 2)
	set("k", 2)
	clock.advance(session.CoalesceWindow / 2)
	set("k", 3)
	require.True(t, s.Undo())
	require.Equal(t, 0, c.v)
	require.False(t, s.Undo())

	require.True(t, s.Redo())
	require.Equal(t, 3, c.v)
	clock.advance(session.CoalesceWindow + time.Millisecond)
	set("k", 4)
	set("other", 5)
	set("k", 6)
	require.True(t, s.Undo())
	require.Equal(t, 5, c.v)
	require.True(t, s.Undo())
	require.Equal(t, 4, c.v)
	require.True(t, s.Undo())
	require.Equal(t, 3, c.v)

	s2 := session.New()
	c2 := &counter{v: 0}
	require.NoError(t, s2.TrackState("counter", c2))
	s2.Recorded("x", "k", func() { c2.v = 1 })
	s2.Recorded("x", "k", func() { c2.v = 0 })
	require.False(t, s2.Undo(), "an edit and its reverse leave nothing to undo")
}

// TestHistoryDepth catches an unbounded stack: after MaxHistory + 5 edits only
// the newest MaxHistory undo.
func TestHistoryDepth(t *testing.T) {
	s := session.New()
	c := &counter{v: 0}
	require.NoError(t, s.TrackState("counter", c))
	for i := range session.MaxHistory + 5 {
		s.Recorded("e", "", func() { c.v = i + 1 })
	}
	n := 0
	for s.Undo() {
		n++
	}
	require.Equal(t, session.MaxHistory, n)
	require.Equal(t, 5, c.v)
}

// TestUndoBodies catches body edits that undo wrongly. On the box and plate:
// removing the box undoes to both bodies, the same meshes and colours, the
// selection on the plate renumbered back, and redo removes it again; colour and
// visibility edits undo one by one; the frame draws what the state says.
func TestUndoBodies(t *testing.T) {
	s := twoBodies(t)
	meshes := []any{s.Bodies()[0].Mesh, s.Bodies()[1].Mesh}
	plateColor := s.Bodies()[1].Color
	cmd(t, s, "body-color", "1 #112233")
	clickAt(t, s, r3.Vec{X: 30, Y: 20, Z: 4}, noMods)
	require.Equal(t, []session.Selection{{Kind: session.KindFace, Body: 1, Index: s.Selection()[0].Index}}, s.Selection())
	sel := s.Selection()
	cmd(t, s, "body-visible", "0 0")
	cmd(t, s, "remove-body", "0")
	require.Equal(t, 1, s.NumBodies())
	require.Equal(t, 0, s.Selection()[0].Body)

	require.True(t, s.Undo()) // remove
	require.Equal(t, 2, s.NumBodies())
	require.Equal(t, meshes, []any{s.Bodies()[0].Mesh, s.Bodies()[1].Mesh})
	require.Equal(t, sel, s.Selection())
	require.False(t, s.Bodies()[0].Visible)
	require.Equal(t, "#112233", session.HexColor(s.Bodies()[1].Color))
	require.Len(t, surfaceCalls(s.Frame()), 1, "the hidden box draws nothing, the plate draws")

	require.True(t, s.Undo()) // visibility
	require.True(t, s.Bodies()[0].Visible)
	require.Len(t, surfaceCalls(s.Frame()), 2)
	require.True(t, s.Redo())
	require.False(t, s.Bodies()[0].Visible)
	require.True(t, s.Redo())
	require.Equal(t, 1, s.NumBodies())
	require.Len(t, surfaceCalls(s.Frame()), 1)

	require.True(t, s.Undo())
	require.True(t, s.Undo())
	require.True(t, s.Undo()) // selection click
	require.Empty(t, s.Selection())
	require.True(t, s.Undo()) // colour
	require.Equal(t, plateColor, s.Bodies()[1].Color)
}

// TestUndoDisplaySectionMeasure covers the other tracked state. Display mode,
// background, the section (on, axis, offset, flip, a second plane), the
// distance tool and its points, and the exploded view each undo to the exact
// earlier state and redo to the later one.
func TestUndoDisplaySectionMeasure(t *testing.T) {
	s := twoBodies(t)
	before := s.State()

	cmd(t, s, "display", "wireframe")
	cmd(t, s, "background", "#336699")
	cmd(t, s, "section", "on")
	cmd(t, s, "section-axis", "z")
	cmd(t, s, "section-flip", "")
	cmd(t, s, "section-add", "x")
	cmd(t, s, "measure", "distance")
	clickPixel(s, 192, 48, noMods)
	clickPixel(s, 216, 16, noMods)
	require.Len(t, s.State().Readouts, 1)
	cmd(t, s, "explode", "1")
	after := s.State()
	require.NotEqual(t, before.Display, after.Display)

	for s.Undo() {
	}
	got := s.State()
	got.History, before.History = session.HistoryInfo{CanUndo: false, CanRedo: false, Undo: "", Redo: ""}, session.HistoryInfo{CanUndo: false, CanRedo: false, Undo: "", Redo: ""}
	require.Equal(t, before, got)
	require.Zero(t, stencilCalls(s.Frame()))

	for s.Redo() {
	}
	got = s.State()
	got.History, after.History = session.HistoryInfo{CanUndo: false, CanRedo: false, Undo: "", Redo: ""}, session.HistoryInfo{CanUndo: false, CanRedo: false, Undo: "", Redo: ""}
	require.Equal(t, after, got)
}

// TestUndoLeavesCamera catches an undo that moves the view: an orbit between
// two edits is not a step, and undoing the edits keeps the orbited camera.
func TestUndoLeavesCamera(t *testing.T) {
	s := boxTopDown(t)
	cmd(t, s, "display", "shaded")
	s.Pointer(mouseEv(session.PointerDown, 1, 100, 60))
	s.Pointer(mouseEv(session.PointerMove, 1, 140, 60))
	s.Pointer(mouseEv(session.PointerUp, 1, 140, 60))
	cam := s.Camera()
	require.NotEqual(t, orthoTopDown(), cam)
	require.Equal(t, "display", s.State().History.Undo)
	require.True(t, s.Undo())
	require.Equal(t, cam, s.Camera())
	require.False(t, s.Undo())
}

// TestUndoKeys catches shortcuts that do not reach the stack: Ctrl-Z and Cmd-Z
// undo, Ctrl-Shift-Z, Cmd-Shift-Z and Ctrl-Y redo, each handled even with an
// empty stack; the plain keys d, c and m are steps; Alt chords are not handled.
func TestUndoKeys(t *testing.T) {
	s := boxTopDown(t)
	require.True(t, s.Key(ctrl("z")), "handled with nothing to undo")
	require.True(t, s.Key(session.KeyEvent{Key: "m", Mods: noMods}))
	require.Equal(t, "shaded", s.State().Display)
	require.True(t, s.Key(session.KeyEvent{Key: "c", Mods: noMods}))
	require.True(t, s.State().Section.On)

	require.True(t, s.Key(ctrl("z")))
	require.False(t, s.State().Section.On)
	require.True(t, s.Key(session.KeyEvent{Key: "z", Mods: session.Mods{Shift: false, Ctrl: false, Alt: false, Meta: true}}))
	require.Equal(t, "shaded-edges", s.State().Display)
	require.True(t, s.Key(session.KeyEvent{Key: "Z", Mods: session.Mods{Shift: true, Ctrl: true, Alt: false, Meta: false}}))
	require.Equal(t, "shaded", s.State().Display)
	require.True(t, s.Key(ctrl("y")))
	require.True(t, s.State().Section.On)
	require.False(t, s.Key(session.KeyEvent{Key: "z", Mods: session.Mods{Shift: false, Ctrl: true, Alt: true, Meta: false}}))
	require.False(t, s.Key(ctrl("f")))
}

// TestUndoContinuousEdits catches slider and colour drags that flood the stack:
// fifty offset commands and fifty colour commands inside the window are two
// steps, and undoing them gives the state before each drag.
func TestUndoContinuousEdits(t *testing.T) {
	s := twoBodies(t)
	newClock(s)
	cmd(t, s, "section", "on")
	start := s.State().Section.Offset
	for i := range 50 {
		cmd(t, s, "section-offset", itoaF(float64(i)/4))
	}
	for i := range 50 {
		cmd(t, s, "body-color", "0 #0000"+hex2(i))
	}
	require.True(t, s.Undo())
	require.Equal(t, drawlist.SolidColor, s.Bodies()[0].Color)
	require.True(t, s.Undo())
	require.Equal(t, start, s.State().Section.Offset)
	require.True(t, s.Undo())
	require.False(t, s.State().Section.On)
	require.False(t, s.Undo())
}

// TestLoadClearsHistory catches steps that outlive the bodies they name: Load
// and Add leave nothing to undo.
func TestLoadClearsHistory(t *testing.T) {
	s := twoBodies(t)
	cmd(t, s, "display", "shaded")
	require.True(t, s.State().History.CanUndo)
	require.NoError(t, s.Load(t.Context(), decodeFixture(t, "box"), []string{"box"}))
	require.False(t, s.State().History.CanUndo)

	cmd(t, s, "display", "wireframe")
	require.NoError(t, s.Add(t.Context(), decodeFixture(t, "plate-hole"), []string{"second"}))
	require.False(t, s.Undo())
}

// TestUndoCommands catches the undo and redo commands: they equal the methods,
// do nothing on empty stacks and are not steps themselves.
func TestUndoCommands(t *testing.T) {
	s := boxTopDown(t)
	cmd(t, s, "undo", "")
	cmd(t, s, "display", "shaded")
	cmd(t, s, "undo", "")
	require.Equal(t, "shaded-edges", s.State().Display)
	require.Equal(t, "display", s.State().History.Redo)
	cmd(t, s, "redo", "")
	require.Equal(t, "shaded", s.State().Display)
	_, err := s.Command("view", "front")
	require.NoError(t, err)
	require.Equal(t, "display", s.State().History.Undo, "a camera command is not a step")
}

func itoaF(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func hex2(i int) string { return strconv.FormatInt(int64(0x10+i), 16) }

// TestPartAdapter catches an adapter that panics or restores from a snapshot of
// another type: a typed part registers, undoes and redoes, and a foreign
// snapshot is ignored and never the same.
func TestPartAdapter(t *testing.T) {
	v := 1
	p := session.Part[int]{
		Snapshotter: func() int { return v },
		Restorer:    func(x int) { v = x },
		Equal:       func(a, b int) bool { return a == b },
	}
	s := session.New()
	require.NoError(t, s.TrackState("v", p))
	s.Recorded("set", "", func() { v = 5 })
	require.True(t, s.Undo())
	require.Equal(t, 1, v)
	require.True(t, s.Redo())
	require.Equal(t, 5, v)

	p.Restore("not an int")
	require.Equal(t, 5, v)
	require.False(t, p.Same("a", "a"))
	require.True(t, p.Same(2, 2))
}
