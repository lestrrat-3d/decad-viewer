package spacemouse

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
)

// MaxSettingsBytes bounds the settings text read.
const MaxSettingsBytes = 4096

// ErrSettings is settings text that is not valid.
var ErrSettings = errors.New("spacemouse: bad settings")

const (
	settingsFormat  = "decad-viewer-spacemouse"
	settingsVersion = 1
)

// settingsFile is the settings as JSON text. The page stores it in the
// browser's local storage.
type settingsFile struct {
	Format      string            `json:"format"`
	Version     int               `json:"version"`
	Enabled     bool              `json:"enabled"`
	Sensitivity float64           `json:"sensitivity"`
	DeadZone    float64           `json:"deadZone"`
	Pan         bool              `json:"pan"`
	Orbit       bool              `json:"orbit"`
	Zoom        bool              `json:"zoom"`
	Dominant    bool              `json:"dominant"`
	Invert      []bool            `json:"invert"`
	Buttons     map[string]string `json:"buttons"`
}

// MarshalSettings returns the navigator's settings as JSON text.
func (n *Navigator) MarshalSettings() ([]byte, error) {
	c := n.cfg
	f := settingsFile{
		Format: settingsFormat, Version: settingsVersion, Enabled: c.Enabled, Sensitivity: c.Sensitivity,
		DeadZone: c.DeadZone, Pan: c.Pan, Orbit: c.Orbit, Zoom: c.Zoom, Dominant: c.Dominant,
		Invert: c.Invert[:], Buttons: map[string]string{},
	}
	for _, e := range n.buttons.Entries() {
		f.Buttons[e.key()] = e.Action
	}
	return json.Marshal(f)
}

// LoadSettings replaces the configuration and the button map from JSON text,
// or changes nothing and returns ErrSettings. It refuses text over
// MaxSettingsBytes, unknown members, a wrong format or version, numbers out of
// range, and unknown actions or button numbers.
func (n *Navigator) LoadSettings(data []byte) error {
	if len(data) > MaxSettingsBytes {
		return fmt.Errorf("%w: over %d bytes", ErrSettings, MaxSettingsBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var f settingsFile
	if err := dec.Decode(&f); err != nil {
		return fmt.Errorf("%w: %w", ErrSettings, err)
	}
	if dec.More() {
		return fmt.Errorf("%w: trailing data", ErrSettings)
	}
	if f.Format != settingsFormat || f.Version != settingsVersion {
		return fmt.Errorf("%w: format %q version %d", ErrSettings, f.Format, f.Version)
	}
	if len(f.Invert) != numAxes {
		return fmt.Errorf("%w: invert needs %d values", ErrSettings, numAxes)
	}
	if !(f.Sensitivity >= MinSensitivity && f.Sensitivity <= MaxSensitivity) || math.IsNaN(f.Sensitivity) {
		return fmt.Errorf("%w: sensitivity %v", ErrSettings, f.Sensitivity)
	}
	if !(f.DeadZone >= 0 && f.DeadZone <= MaxDeadZone) {
		return fmt.Errorf("%w: dead zone %v", ErrSettings, f.DeadZone)
	}
	var bm ButtonMap
	for k, v := range f.Buttons {
		i, err := strconv.Atoi(k)
		if err != nil {
			return fmt.Errorf("%w: button %q", ErrSettings, k)
		}
		if err := bm.Assign(i, v); err != nil {
			return fmt.Errorf("%w: %w", ErrSettings, err)
		}
	}
	c := Config{
		Enabled: f.Enabled, Sensitivity: f.Sensitivity, DeadZone: f.DeadZone,
		Pan: f.Pan, Orbit: f.Orbit, Zoom: f.Zoom, Dominant: f.Dominant, Invert: [numAxes]bool{},
	}
	copy(c.Invert[:], f.Invert)
	n.cfg = c
	n.buttons = bm
	return nil
}
