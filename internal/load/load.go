// Package load is layer L1: it reads decad's binary body interchange and
// decad-written STEP files and returns tessellated bodies. It sniffs the
// format, splits binary input into frames, enforces the caller's limits before
// decad allocates anything sized by a header field, and calls decad's public
// readers. It never recovers from a panic.
package load

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad/bodywire"
	"github.com/lestrrat-3d/units"
)

// ErrMalformed marks a framing fault L1 detects itself: an empty input, a
// truncated header, a declared length beyond the remaining input, or an
// unknown magic.
var ErrMalformed = errors.New("load: malformed input")

// ErrLimit marks a limit in [Limits] that the input exceeds.
var ErrLimit = errors.New("load: limit exceeded")

// STEPChordMM is the chord tolerance in mm decad.ReadSTEP samples curves at. It
// is fixed by decad and is not a Limits field.
const STEPChordMM = 0.01

// MinChordMM and MaxChordMM bound Limits.ChordMM. A chord under MinChordMM
// would only hit the triangle limit, and one over MaxChordMM is not a surface.
const (
	MinChordMM = 0.0005
	MaxChordMM = 10.0
)

// Limits bounds what Decode accepts. Every field must be positive and
// ChordMM within [MinChordMM, MaxChordMM]; any other value is ErrLimit.
type Limits struct {
	// MaxInputBytes is the most bytes Decode reads from the reader.
	MaxInputBytes int64
	// MaxDecodedBytes is the most uncompressed payload bytes, summed over the
	// frames' declared sizes.
	MaxDecodedBytes int64
	// MaxTriangles is the most triangles one body may tessellate to.
	MaxTriangles int
	// MaxBodies is the most frames one input may hold. A STEP file is one body.
	MaxBodies int
	// ChordMM is the chord tolerance in mm that curved faces are tessellated
	// at. A faceted frame whose sender claims a larger bound is tessellated at
	// that bound instead. It does not apply to STEP input, which decad samples at
	// STEPChordMM.
	ChordMM float64
}

// DefaultLimits returns the limits the viewer uses.
func DefaultLimits() Limits {
	return Limits{
		MaxInputBytes:   128 << 20,
		MaxDecodedBytes: 256 << 20,
		MaxTriangles:    2_000_000,
		MaxBodies:       64,
		ChordMM:         0.1,
	}
}

func (l Limits) validate() error {
	if l.MaxInputBytes <= 0 || l.MaxDecodedBytes <= 0 || l.MaxTriangles <= 0 || l.MaxBodies <= 0 ||
		!(l.ChordMM >= MinChordMM && l.ChordMM <= MaxChordMM) {
		return fmt.Errorf("%w: every limit must be positive and the chord between %g and %g mm",
			ErrLimit, MinChordMM, MaxChordMM)
	}
	return nil
}

// SenderBound is the bound a faceted frame's sender claims for its boundary.
// decad does not prove it on receipt, so a viewer must present it as the
// sender's claim.
type SenderBound struct {
	// Present is false for an analytic frame, which carries no claim.
	Present bool
	// MM is the claimed bound in mm. It is zero when Present is false.
	MM float64
}

// Body is one decoded frame.
type Body struct {
	// Mesh is the tessellation, in mm.
	Mesh *decad.MeshBody
	// Sheet reports whether the sender's body was a sheet. For STEP input it is
	// true when the mesh has boundary edges.
	Sheet bool
	// Magic is the frame magic: "DCS1", "DCS2" or "DCS3", or "STEP" for a STEP file.
	Magic string
	// ChordMM is the chord tolerance the body was tessellated at: STEPChordMM
	// for STEP input.
	ChordMM float64
	// SenderBound is the sender's claimed boundary bound.
	SenderBound SenderBound
}

// Decode reads r and returns the bodies in input order, or no bodies and an
// error. Input that starts with the STEP header (after optional white space)
// is one STEP file and gives one body. Any other input is a sequence of
// binary frames, one body each. It reads at most lim.MaxInputBytes+1 bytes from r.
// ctx and r must not be nil.
//
// Errors satisfy errors.Is for exactly one of ErrMalformed, ErrLimit, a decad
// sentinel (decad.ErrMalformedMesh, decad.ErrMeshTooLarge,
// decad.ErrUnsupported) or the context's error.
func Decode(ctx context.Context, r io.Reader, lim Limits) ([]Body, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := lim.validate(); err != nil {
		return nil, err
	}
	data, err := readBounded(r, lim.MaxInputBytes)
	if err != nil {
		return nil, err
	}
	if isSTEP(data) {
		b, err := decodeSTEP(ctx, data, lim)
		if err != nil {
			return nil, err
		}
		return []Body{b}, nil
	}
	frames, err := splitFrames(data, lim)
	if err != nil {
		return nil, err
	}

	bodies := make([]Body, 0, len(frames))
	for _, f := range frames {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		b, err := decodeFrame(ctx, f, lim)
		if err != nil {
			return nil, err
		}
		bodies = append(bodies, b)
	}
	return bodies, nil
}

// readBounded reads r to its end, or fails with ErrLimit once more than max
// bytes have been read. It never reads more than max+1 bytes.
func readBounded(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: input is larger than %d bytes", ErrLimit, limit)
	}
	return data, nil
}

// stepHeader is the first token of every STEP file.
const stepHeader = "ISO-10303-21;"

// isSTEP reports whether data starts with the STEP header after white space.
func isSTEP(data []byte) bool {
	return bytes.HasPrefix(bytes.TrimLeft(data, " \t\r\n"), []byte(stepHeader))
}

// decodeSTEP hands a STEP file to decad. decad refuses a mesh over the
// triangle limit before it allocates the triangles, and an assembly or a
// surface it cannot read is decad.ErrUnsupported.
func decodeSTEP(ctx context.Context, data []byte, lim Limits) (Body, error) {
	mesh, err := decad.ReadSTEP(ctx, bytes.NewReader(data),
		decad.WithMaxMeshTriangles(lim.MaxTriangles), decad.WithMaxMeshBytes(lim.MaxInputBytes))
	if err != nil {
		return Body{}, err
	}
	rep := mesh.Report()
	if rep.Triangles > lim.MaxTriangles {
		return Body{}, fmt.Errorf("%w: body has %d triangles, limit %d", ErrLimit, rep.Triangles, lim.MaxTriangles)
	}
	return Body{
		Mesh: mesh, Sheet: rep.BoundaryEdges > 0, Magic: "STEP", ChordMM: STEPChordMM,
		SenderBound: SenderBound{Present: false, MM: 0},
	}, nil
}

// decodeFrame hands one frame to decad and tessellates the result.
func decodeFrame(ctx context.Context, frame []byte, lim Limits) (Body, error) {
	wire, err := bodywire.Read(ctx, bytes.NewReader(frame))
	if err != nil {
		return Body{}, err
	}
	body := Body{
		Mesh: nil, Sheet: wire.IsSheet(), Magic: string(frame[:magicLen]), ChordMM: lim.ChordMM,
		SenderBound: SenderBound{Present: false, MM: 0},
	}
	if bound, ok := wire.SourceBoundaryBound(); ok {
		mm, err := bound.In(units.Millimeter)
		if err != nil {
			return Body{}, err
		}
		body.SenderBound = SenderBound{Present: true, MM: mm}
		body.ChordMM = max(body.ChordMM, mm)
	}

	mesh, err := wire.Tessellate(ctx, units.Millimeters(body.ChordMM), decad.WithMaxMeshTriangles(lim.MaxTriangles))
	if err != nil {
		return Body{}, err
	}
	if mesh.Report().Triangles > lim.MaxTriangles {
		return Body{}, fmt.Errorf("%w: body has %d triangles, limit %d", ErrLimit, mesh.Report().Triangles, lim.MaxTriangles)
	}
	body.Mesh = mesh
	return body, nil
}
