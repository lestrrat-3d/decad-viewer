package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/lestrrat-3d/decad-viewer/internal/scene"
)

// ErrCommand marks a command the session does not know or cannot run with the
// argument it got.
var ErrCommand = errors.New("session: bad command")

// presetNames maps the view command's argument to a preset.
var presetNames = map[string]scene.ViewPreset{
	"front": scene.ViewFront, "back": scene.ViewBack, "left": scene.ViewLeft, "right": scene.ViewRight,
	"top": scene.ViewTop, "bottom": scene.ViewBottom, "iso": scene.ViewIso,
}

// Command runs a named command with a string argument and returns its result
// as JSON. The page's buttons and the keyboard shortcuts reach the same
// camera operations. Commands:
//
//	view <front|back|left|right|top|bottom|iso>
//	fit
//	projection <persp|ortho|toggle>
//	zoom <in|out>
//	pickmode <auto|body|face|edge>
//	clear-selection
//	deselect <index in the selection list>
//	fit-selection
func (s *Session) Command(name, arg string) (string, error) {
	switch name {
	case "view":
		preset, ok := presetNames[arg]
		if !ok {
			return "", fmt.Errorf("%w: unknown view %q", ErrCommand, arg)
		}
		s.sc.SetPreset(preset, s.vp.Aspect())
	case "fit":
		s.sc.Fit(s.vp.Aspect())
	case "projection":
		switch arg {
		case "persp":
			s.sc.SetProjection(scene.Perspective)
		case "ortho":
			s.sc.SetProjection(scene.Orthographic)
		case "toggle":
			s.toggleProjection()
		default:
			return "", fmt.Errorf("%w: unknown projection %q", ErrCommand, arg)
		}
	case "pickmode":
		mode, ok := pickModeNames[arg]
		if !ok {
			return "", fmt.Errorf("%w: unknown pick mode %q", ErrCommand, arg)
		}
		s.SetPickMode(mode)
	case "clear-selection":
		s.ClearSelection()
	case "deselect":
		i, err := strconv.Atoi(arg)
		if err != nil || i < 0 || i >= len(s.selection) {
			return "", fmt.Errorf("%w: no selection item %q", ErrCommand, arg)
		}
		s.selection = slices.Delete(s.selection, i, i+1)
	case "fit-selection":
		s.fitSelection()
	case "zoom":
		key := map[string]string{"in": "+", "out": "-"}[arg]
		if key == "" {
			return "", fmt.Errorf("%w: unknown zoom %q", ErrCommand, arg)
		}
		s.Key(KeyEvent{Key: key, Mods: Mods{Shift: false, Ctrl: false, Alt: false, Meta: false}})
	default:
		return "", fmt.Errorf("%w: unknown command %q", ErrCommand, name)
	}
	return "{}", nil
}

// BodyInfo describes one body in State.
type BodyInfo struct {
	Name      string  `json:"name"`
	Sheet     bool    `json:"sheet"`
	Format    string  `json:"format"`
	ChordMM   float64 `json:"chordMM"`
	Triangles int     `json:"triangles"`
}

// SelectionInfo describes one selected item in State.
type SelectionInfo struct {
	Kind  string `json:"kind"`
	Body  int    `json:"body"`
	Index int    `json:"index"`
	Label string `json:"label"`
}

// State is what the page needs to draw its panels.
type State struct {
	Bodies     []BodyInfo      `json:"bodies"`
	Projection string          `json:"projection"`
	PickMode   string          `json:"pickMode"`
	Selection  []SelectionInfo `json:"selection"`
}

// State returns a snapshot of the session for the page.
func (s *Session) State() State {
	st := State{
		Bodies: make([]BodyInfo, 0, len(s.bodies)), Projection: "persp", PickMode: s.mode.String(),
		Selection: make([]SelectionInfo, 0, len(s.selection)),
	}
	for _, sel := range s.selection {
		st.Selection = append(st.Selection, SelectionInfo{
			Kind: sel.Kind.String(), Body: sel.Body, Index: sel.Index, Label: s.label(sel),
		})
	}
	if s.sc.Camera.Projection == scene.Orthographic {
		st.Projection = "ortho"
	}
	for _, b := range s.bodies {
		st.Bodies = append(st.Bodies, BodyInfo{
			Name: b.Name, Sheet: b.Sheet, Format: b.Magic, ChordMM: b.ChordMM, Triangles: len(b.Mesh.Indices) / 3,
		})
	}
	return st
}

// StateJSON returns State as JSON.
func (s *Session) StateJSON() (string, error) {
	out, err := json.Marshal(s.State())
	return string(out), err
}

// fitSelection frames the selected items, or the whole scene when nothing is
// selected.
func (s *Session) fitSelection() {
	if b, ok := s.selectionBounds(s.selection); ok {
		s.sc.FitBounds(b, s.vp.Aspect())
		return
	}
	s.sc.Fit(s.vp.Aspect())
}
