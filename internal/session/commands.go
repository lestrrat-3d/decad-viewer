package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/lestrrat-3d/decad-viewer/internal/drawlist"
	"github.com/lestrrat-3d/decad-viewer/internal/load"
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
//	display <shaded-edges|shaded|wireframe|hidden-line>
//	background <#rrggbb>
//	body-visible <index> <0|1>
//	body-color <index> <#rrggbb>
//	remove-body <index>
//	isolate <index>
//	show-all
//	save-view                 returns the view as JSON
//	restore-view <json>       applies a saved view; returns {"warnings": [...]}
//	measure <off|distance|clear>
//	density <g/cm3>
//	section <on|off|toggle>
//	section-axis <x|y|z>
//	section-offset <mm>
//	section-flip
//	section-add <x|y|z>       adds a plane and makes it the current one
//	section-remove <index>
//	section-select <index>    the plane the section commands change
//	section-animate <on|off|toggle>
//	explode <factor>          0 to scene.MaxExplodeFactor
//	explode-axis <radial|x|y|z>
//	pickmode <auto|body|face|edge>
//	clear-selection
//	deselect <index in the selection list>
//	fit-selection
//	undo
//	redo
//
// Every command that changes tracked scene state is one undo step; see Tracked.
// The camera commands, save-view and pickmode are not steps.
func (s *Session) Command(name, arg string) (string, error) {
	switch name {
	case "undo":
		s.Undo()
		return "{}", nil
	case "redo":
		s.Redo()
		return "{}", nil
	}
	if _, skip := notUndoable[name]; skip {
		return s.command(name, arg)
	}
	var out string
	var err error
	s.Recorded(name, coalesceKey(name, arg), func() { out, err = s.command(name, arg) })
	return out, err
}

// notUndoable are the commands that move the camera, read state or change a
// mode that is not scene state.
var notUndoable = map[string]struct{}{
	"view": {}, "fit": {}, "projection": {}, "zoom": {}, "fit-selection": {}, "save-view": {}, "pickmode": {},
}

// coalesceKey names the continuous edits, whose repeated commands extend one
// step: slider and colour picker drags. Other commands return the empty key.
func coalesceKey(name, arg string) string {
	switch name {
	case "section-offset", "explode", "background", "density":
		return name
	case "body-color":
		if i, _, ok := strings.Cut(arg, " "); ok {
			return name + " " + i
		}
	}
	return ""
}

// command runs a command without recording it.
func (s *Session) command(name, arg string) (string, error) {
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
	case "display":
		i := slices.Index(displayNames[:], arg)
		if i < 0 {
			return "", fmt.Errorf("%w: unknown display mode %q", ErrCommand, arg)
		}
		s.SetDisplay(drawlist.DisplayMode(i))
	case "background":
		c, err := ParseHexColor(arg)
		if err != nil {
			return "", err
		}
		s.SetBackground(c)
	case "body-visible":
		i, v, err := s.bodyArg(arg, true)
		if err != nil || (v != "0" && v != "1") {
			return "", fmt.Errorf("%w: body-visible wants an index and 0 or 1, got %q", ErrCommand, arg)
		}
		s.SetVisible(i, v == "1")
	case "body-color":
		i, v, err := s.bodyArg(arg, true)
		if err != nil {
			return "", err
		}
		c, err := ParseHexColor(v)
		if err != nil {
			return "", err
		}
		s.SetColor(i, c)
	case "remove-body":
		i, _, err := s.bodyArg(arg, false)
		if err != nil {
			return "", err
		}
		s.Remove(i)
	case "isolate":
		i, _, err := s.bodyArg(arg, false)
		if err != nil {
			return "", err
		}
		s.Isolate(i)
	case "show-all":
		s.ShowAll()
	case "save-view":
		out, err := s.SaveView()
		return string(out), err
	case "restore-view":
		warnings, err := s.RestoreView([]byte(arg))
		if err != nil {
			return "", err
		}
		out, merr := json.Marshal(map[string][]string{"warnings": append([]string{}, warnings...)})
		return string(out), merr
	case "measure", "density":
		if err := s.measureCommand(name, arg); err != nil {
			return "", err
		}
	case "section", "section-axis", "section-offset", "section-flip",
		"section-add", "section-remove", "section-select", "section-animate":
		if err := s.sectionCommand(name, arg); err != nil {
			return "", err
		}
	case "explode", "explode-axis":
		if err := s.explodeCommand(name, arg); err != nil {
			return "", err
		}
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
	Name          string   `json:"name"`
	Sheet         bool     `json:"sheet"`
	Format        string   `json:"format"`
	ChordMM       float64  `json:"chordMM"`
	SenderBoundMM *float64 `json:"senderBoundMM,omitempty"`
	Triangles     int      `json:"triangles"`
	Color         string   `json:"color"`
	Visible       bool     `json:"visible"`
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
	Display    string          `json:"display"`
	Background string          `json:"background"`
	Selection  []SelectionInfo `json:"selection"`
	Section    SectionInfo     `json:"section"`
	Planes     PlanesInfo      `json:"sectionPlanes"`
	// SectionReadings is the cut of each visible solid body by each plane.
	SectionReadings []SectionReading `json:"sectionReadings"`
	Explode         ExplodeInfo      `json:"explode"`
	Measure         MeasureInfo      `json:"measure"`
	Readouts        []Readout        `json:"readouts"`
	History         HistoryInfo      `json:"history"`
}

// State returns a snapshot of the session for the page.
func (s *Session) State() State {
	st := State{
		Bodies: make([]BodyInfo, 0, len(s.bodies)), Projection: "persp", PickMode: s.mode.String(),
		Display: DisplayName(s.display), Background: HexColor(s.background),
		Selection: make([]SelectionInfo, 0, len(s.selection)), Section: s.sectionInfo(), Planes: s.planesInfo(), SectionReadings: s.sectionReadings(), Explode: s.explodeInfo(),
		Measure: s.measureInfo(), Readouts: s.readouts(), History: s.historyInfo(),
	}
	for _, sel := range s.selection {
		st.Selection = append(st.Selection, SelectionInfo{
			Kind: sel.Kind.String(), Body: sel.Body, Index: sel.Index, Label: s.label(sel),
		})
	}
	if s.sc.Camera.Projection == scene.Orthographic {
		st.Projection = "ortho"
	}
	st.Bodies = s.BodyInfo(len(s.bodies))
	return st
}

// BodyInfo returns display information without computing selection or section readings.
func (s *Session) BodyInfo(limit int) []BodyInfo {
	bodies := make([]BodyInfo, 0, min(limit, len(s.bodies)))
	for _, b := range s.bodies[:cap(bodies)] {
		var senderBound *float64
		if b.Magic == load.DisplayMeshMagic && b.SenderBound.Present {
			senderBound = new(b.SenderBound.MM)
		}
		bodies = append(bodies, BodyInfo{
			Name: b.Name, Sheet: b.Sheet, Format: b.Magic, ChordMM: b.ChordMM, Triangles: len(b.Mesh.Indices) / 3,
			SenderBoundMM: senderBound, Color: HexColor(b.Color), Visible: b.Visible,
		})
	}
	return bodies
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
