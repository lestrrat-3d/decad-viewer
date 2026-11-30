package spacemouse

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// MaxButtons is the number of buttons a report can name.
const MaxButtons = 64

// ErrAction is an action name that is not in Actions, or a button number out
// of range.
var ErrAction = errors.New("spacemouse: bad button action")

// Actions lists the commands a button can run. Each is a session command
// name and its argument, separated by a space.
func Actions() []string {
	return []string{
		"view front", "view back", "view left", "view right", "view top", "view bottom", "view iso",
		"fit", "fit-selection", "projection toggle",
	}
}

// ParseAction splits an action into the session command name and argument.
func ParseAction(action string) (name, arg string, err error) {
	if !slices.Contains(Actions(), action) {
		return "", "", fmt.Errorf("%w: %q", ErrAction, action)
	}
	name, arg, _ = strings.Cut(action, " ")
	return name, arg, nil
}

// ButtonMap says which action each button runs.
type ButtonMap struct {
	actions map[int]string
}

// DefaultButtons maps the first two buttons, which every model has: the first
// fits the scene and the second shows the iso view. Other buttons are assigned
// by the user, since their numbering differs between models.
func DefaultButtons() ButtonMap {
	return ButtonMap{actions: map[int]string{0: "fit", 1: "view iso"}}
}

// Assign makes a button run an action.
func (b *ButtonMap) Assign(button int, action string) error {
	if button < 0 || button >= MaxButtons {
		return fmt.Errorf("%w: button %d", ErrAction, button)
	}
	if _, _, err := ParseAction(action); err != nil {
		return err
	}
	if b.actions == nil {
		b.actions = map[int]string{}
	}
	b.actions[button] = action
	return nil
}

// Clear removes a button's action.
func (b *ButtonMap) Clear(button int) { delete(b.actions, button) }

// Action returns a button's action.
func (b *ButtonMap) Action(button int) (string, bool) {
	a, ok := b.actions[button]
	return a, ok
}

// Entries returns the assignments as button number and action, by button.
func (b *ButtonMap) Entries() []ButtonEntry {
	out := make([]ButtonEntry, 0, len(b.actions))
	for k, v := range b.actions {
		out = append(out, ButtonEntry{Button: k, Action: v})
	}
	slices.SortFunc(out, func(x, y ButtonEntry) int { return x.Button - y.Button })
	return out
}

// ButtonEntry is one assignment.
type ButtonEntry struct {
	Button int
	Action string
}

func (e ButtonEntry) key() string { return strconv.Itoa(e.Button) }
