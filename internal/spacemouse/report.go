// Package spacemouse decodes the HID input reports of 3Dconnexion 6-DoF
// devices (SpaceMouse family). It imports no syscall/js: the page reads the
// device with WebHID and hands each report's id and payload here.
//
// Some devices send translation and rotation in separate reports. Others put
// all six axes in report 1. The page selects the layout from the descriptor.
package spacemouse

import (
	"errors"
	"fmt"
)

// Report ids of the layout this package decodes.
const (
	ReportTranslation = 1
	ReportRotation    = 2
	ReportButtons     = 3
)

const (
	// axisBytes is the payload of a translation or rotation report: three
	// signed 16-bit little-endian values.
	axisBytes = 6
	// maxButtonBytes is how many payload bytes of a button report are read.
	maxButtonBytes = 8
)

var (
	// ErrShort is a report whose payload is shorter than its layout needs.
	ErrShort = errors.New("spacemouse: report too short")
	// ErrUnknown is a report id this package has no layout for.
	ErrUnknown = errors.New("spacemouse: unknown report id")
)

// Kind says what a decoded report carries.
type Kind uint8

const (
	// KindUnknown is a report this package cannot decode.
	KindUnknown Kind = iota
	// KindTranslation carries the push along x, y and z.
	KindTranslation
	// KindRotation carries the tilt about x, y and z.
	KindRotation
	// KindButtons carries the button bitmask.
	KindButtons
	// KindMotion carries both translation and rotation.
	KindMotion
)

// Report is one decoded input report.
type Report struct {
	Kind Kind
	// Axes holds x, y and z for a translation, rotation or motion report, as the
	// device sent them: signed, 0 at rest, about +-350 at full deflection.
	Axes [3]int16
	// Rotation holds rx, ry and rz for a combined motion report.
	Rotation [3]int16
	// Buttons has bit n set when button n is down, for a button report.
	Buttons uint64
}

// Decode decodes the payload of the input report with the given id; data does
// not include the id byte, which is how WebHID delivers it. Bytes past a
// layout's size are ignored. An unknown id returns ErrUnknown and a payload
// shorter than its layout returns ErrShort, both with a KindUnknown report.
func Decode(id uint8, data []byte) (Report, error) {
	return DecodeWithLayout(id, data, false)
}

// DecodeWithLayout reads both triplets from report 1 when combined is true.
func DecodeWithLayout(id uint8, data []byte, combined bool) (Report, error) {
	switch id {
	case ReportTranslation, ReportRotation:
		size := axisBytes
		if id == ReportTranslation && combined {
			size *= 2
		}
		if len(data) < size {
			return Report{}, fmt.Errorf("%w: id %d has %d bytes, want %d", ErrShort, id, len(data), size)
		}
		var r Report
		r.Kind, r.Axes = KindTranslation, decodeAxes(data)
		if id == ReportRotation {
			r.Kind = KindRotation
		} else if combined {
			r.Kind, r.Rotation = KindMotion, decodeAxes(data[axisBytes:])
		}
		return r, nil
	case ReportButtons:
		if len(data) == 0 {
			return Report{}, fmt.Errorf("%w: id %d has no bytes", ErrShort, id)
		}
		var r Report
		r.Kind = KindButtons
		for i := 0; i < len(data) && i < maxButtonBytes; i++ {
			r.Buttons |= uint64(data[i]) << (8 * i)
		}
		return r, nil
	}
	return Report{}, fmt.Errorf("%w: %d", ErrUnknown, id)
}

func decodeAxes(data []byte) [3]int16 {
	var axes [3]int16
	for i := range axes {
		axes[i] = int16(uint16(data[2*i]) | uint16(data[2*i+1])<<8) //nolint:gosec // two's complement reinterpretation
	}
	return axes
}

// String describes the report in one line for the diagnostic view.
func (r Report) String() string {
	switch r.Kind {
	case KindTranslation:
		return fmt.Sprintf("translation x=%d y=%d z=%d", r.Axes[0], r.Axes[1], r.Axes[2])
	case KindRotation:
		return fmt.Sprintf("rotation rx=%d ry=%d rz=%d", r.Axes[0], r.Axes[1], r.Axes[2])
	case KindMotion:
		return fmt.Sprintf("translation x=%d y=%d z=%d rotation rx=%d ry=%d rz=%d",
			r.Axes[0], r.Axes[1], r.Axes[2], r.Rotation[0], r.Rotation[1], r.Rotation[2])
	case KindButtons:
		return fmt.Sprintf("buttons 0x%x", r.Buttons)
	case KindUnknown:
	}
	return "unknown"
}
