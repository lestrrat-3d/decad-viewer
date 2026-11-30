package session

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

// Tracked is a piece of scene state that undo and redo can restore. The
// session's own state (bodies, selection, appearance, section, measured points,
// the exploded view) is tracked through this interface, and so can any other
// state a feature adds: register it with Session.TrackState.
//
// Snapshots are opaque values the Tracked part makes and reads back. A snapshot
// MUST NOT change after Snapshot returns it, so a part clones any slice or map
// it holds. The camera is not tracked: moving the view is not an edit.
type Tracked interface {
	// Snapshot returns the current state.
	Snapshot() any
	// Restore makes the state equal to a snapshot this part returned, and
	// refreshes whatever is derived from the state.
	Restore(snapshot any)
	// Same reports whether two snapshots hold the same state. Undo restores
	// only the parts whose state differs, and an action that changed no part
	// is not recorded.
	Same(a, b any) bool
}

// Part adapts typed functions to Tracked, so a feature does not write type
// assertions. T is the snapshot type; Snapshot MUST return a value that later
// changes to the state cannot alter.
type Part[T any] struct {
	Snapshotter func() T
	Restorer    func(T)
	Equal       func(a, b T) bool
}

// Snapshot implements Tracked.
func (p Part[T]) Snapshot() any { return p.Snapshotter() }

// Restore implements Tracked. A snapshot of another type is ignored.
func (p Part[T]) Restore(snapshot any) {
	if v, ok := snapshot.(T); ok {
		p.Restorer(v)
	}
}

// Same implements Tracked. Snapshots of another type are never the same.
func (p Part[T]) Same(a, b any) bool {
	x, okx := a.(T)
	y, oky := b.(T)
	return okx && oky && p.Equal(x, y)
}

// ErrTrack marks a TrackState call with an empty or already used name, or a nil
// part.
var ErrTrack = errors.New("session: cannot track state")

const (
	// MaxHistory is the most undo steps kept. The oldest is dropped first.
	MaxHistory = 100
	// CoalesceWindow is how long after a step the same continuous edit (a slider
	// or a colour picker) extends that step instead of adding another.
	CoalesceWindow = 750 * time.Millisecond
)

// part is a registered Tracked with its name.
type part struct {
	name string
	t    Tracked
}

// snapshots maps a part name to its snapshot.
type snapshots map[string]any

// step is one undoable edit: the state before and after it. A part registered
// after the step has no entry and is left alone by it.
type step struct {
	label         string
	key           string
	at            time.Time
	before, after snapshots
}

// history is the undo and redo stacks.
type history struct {
	parts []part
	undo  []step
	redo  []step
	now   func() time.Time
}

func newHistory() *history {
	return &history{parts: nil, undo: nil, redo: nil, now: time.Now}
}

func (h *history) capture() snapshots {
	out := make(snapshots, len(h.parts))
	for _, p := range h.parts {
		out[p.name] = p.t.Snapshot()
	}
	return out
}

// differs reports whether any part named in both sets holds different state.
func (h *history) differs(a, b snapshots) bool {
	for _, p := range h.parts {
		x, okx := a[p.name]
		y, oky := b[p.name]
		if okx && oky && !p.t.Same(x, y) {
			return true
		}
	}
	return false
}

// apply restores every part of target that differs from the current state.
func (h *history) apply(target snapshots) {
	cur := h.capture()
	for _, p := range h.parts {
		want, ok := target[p.name]
		if ok && !p.t.Same(cur[p.name], want) {
			p.t.Restore(want)
		}
	}
}

// TrackState registers a part so undo and redo restore it. name MUST be unique
// and t MUST NOT be nil. Parts are restored in registration order, so a part
// that depends on another registers after it. Steps recorded before the call
// leave the part alone.
func (s *Session) TrackState(name string, t Tracked) error {
	if name == "" || t == nil {
		return fmt.Errorf("%w: a part needs a name and a value", ErrTrack)
	}
	h := s.history
	if slices.ContainsFunc(h.parts, func(p part) bool { return p.name == name }) {
		return fmt.Errorf("%w: %q is already tracked", ErrTrack, name)
	}
	h.parts = append(h.parts, part{name: name, t: t})
	return nil
}

// Recorded runs fn and, if it changed tracked state, records the change as one
// undo step named label and clears the redo stack. key groups continuous edits:
// when the previous step has the same non-empty key and is within
// CoalesceWindow, the change extends it. Features call Recorded around a state
// change that does not come through Command, Pointer or Key.
func (s *Session) Recorded(label, key string, fn func()) {
	h := s.history
	before := h.capture()
	fn()
	after := h.capture()
	if !h.differs(before, after) {
		return
	}
	now := h.now()
	h.redo = nil
	if n := len(h.undo); n > 0 && key != "" && h.undo[n-1].key == key && now.Sub(h.undo[n-1].at) <= CoalesceWindow {
		last := &h.undo[n-1]
		last.after, last.at = after, now
		if !h.differs(last.before, last.after) {
			h.undo = h.undo[:n-1]
		}
		return
	}
	h.undo = append(h.undo, step{label: label, key: key, at: now, before: before, after: after})
	if len(h.undo) > MaxHistory {
		h.undo = slices.Delete(h.undo, 0, len(h.undo)-MaxHistory)
	}
}

// Undo reverts the last recorded step and reports whether there was one.
func (s *Session) Undo() bool {
	h := s.history
	n := len(h.undo)
	if n == 0 {
		return false
	}
	st := h.undo[n-1]
	h.undo = h.undo[:n-1]
	h.apply(st.before)
	h.redo = append(h.redo, st)
	s.afterHistory()
	return true
}

// Redo reapplies the last undone step and reports whether there was one.
func (s *Session) Redo() bool {
	h := s.history
	n := len(h.redo)
	if n == 0 {
		return false
	}
	st := h.redo[n-1]
	h.redo = h.redo[:n-1]
	h.apply(st.after)
	st.at = time.Time{}
	h.undo = append(h.undo, st)
	s.afterHistory()
	return true
}

// afterHistory drops what an undo or redo leaves stale: the hover and the last
// pick, and the undone step's continuous-edit window.
func (s *Session) afterHistory() {
	s.hasHover, s.hasLast = false, false
	s.hoverDirty = s.hoverValid
	if n := len(s.history.undo); n > 0 {
		s.history.undo[n-1].at = time.Time{}
	}
}

// ClearHistory forgets every undo and redo step. Loading bodies calls it: a
// step refers to the bodies it was recorded on.
func (s *Session) ClearHistory() {
	s.history.undo, s.history.redo = nil, nil
}

// SetClock replaces the clock that times continuous-edit grouping. It exists so
// tests do not wait for real time.
func (s *Session) SetClock(now func() time.Time) { s.history.now = now }

// HistoryInfo is undo and redo in State: whether each is possible and the
// label of the step it would act on.
type HistoryInfo struct {
	CanUndo bool   `json:"canUndo"`
	CanRedo bool   `json:"canRedo"`
	Undo    string `json:"undo"`
	Redo    string `json:"redo"`
}

func (s *Session) historyInfo() HistoryInfo {
	h := s.history
	out := HistoryInfo{CanUndo: len(h.undo) > 0, CanRedo: len(h.redo) > 0, Undo: "", Redo: ""}
	if n := len(h.undo); n > 0 {
		out.Undo = h.undo[n-1].label
	}
	if n := len(h.redo); n > 0 {
		out.Redo = h.redo[n-1].label
	}
	return out
}
