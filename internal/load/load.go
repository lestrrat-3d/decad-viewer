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
	"image/color"
	"io"

	"github.com/lestrrat-3d/decad"
	"github.com/lestrrat-3d/decad/bodywire"
	"github.com/lestrrat-3d/r3"
	"github.com/lestrrat-3d/units"
)

// ErrMalformed marks a framing fault L1 detects itself: an empty input, a
// truncated header, a declared length beyond the remaining input, or an
// unknown magic.
var ErrMalformed = errors.New("load: malformed input")

// ErrLimit marks a limit in [Limits] that the input exceeds.
var ErrLimit = errors.New("load: limit exceeded")

// STEPChordMM is the chord tolerance in mm decad reads STEP curves at when
// Limits.STEPChord is zero.
const STEPChordMM = 0.01

// MinChordMM and MaxChordMM bound Limits.ChordMM and Limits.STEPChord. A chord under MinChordMM
// would only hit the triangle limit, and one over MaxChordMM is not a surface.
const (
	MinChordMM = 0.0005
	MaxChordMM = 10.0
)

// Limits bounds what Decode accepts. Byte, body and per-body triangle limits
// must be positive. The aggregate triangle limit may be zero.
type Limits struct {
	// MaxInputBytes is the most bytes Decode reads from the reader.
	MaxInputBytes int64
	// MaxDecodedBytes is the most uncompressed payload bytes, summed over the
	// frames' declared sizes.
	MaxDecodedBytes int64
	// MaxTriangles is the most triangles one body may tessellate to.
	MaxTriangles int
	// MaxTotalTriangles bounds all decoded bodies. Zero disables this limit.
	MaxTotalTriangles int
	// MaxBodies is the most frames or STEP assembly occurrences one input may hold.
	MaxBodies int
	// ChordMM is the chord tolerance in mm that curved faces are tessellated
	// at. A faceted frame whose sender claims a larger bound is tessellated at
	// that bound instead. It does not apply to STEP input; see STEPChord.
	ChordMM float64
	// STEPChord is the chord tolerance in mm decad cuts the circular edges of a
	// STEP file at, for a single body and for every part of an assembly. Zero
	// means STEPChordMM; any other value must lie in [MinChordMM, MaxChordMM].
	STEPChord float64
}

// DefaultLimits returns the limits the viewer uses.
func DefaultLimits() Limits {
	return Limits{
		MaxInputBytes:     128 << 20,
		MaxDecodedBytes:   256 << 20,
		MaxTriangles:      2_000_000,
		MaxTotalTriangles: 0,
		MaxBodies:         128,
		ChordMM:           0.1,
		STEPChord:         0,
	}
}

func (l Limits) validate() error {
	if l.MaxInputBytes <= 0 || l.MaxDecodedBytes <= 0 || l.MaxTriangles <= 0 || l.MaxTotalTriangles < 0 || l.MaxBodies <= 0 ||
		!(l.ChordMM >= MinChordMM && l.ChordMM <= MaxChordMM) ||
		(l.STEPChord != 0 && !(l.STEPChord >= MinChordMM && l.STEPChord <= MaxChordMM)) {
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
	// true when the received STEP product is a sheet.
	Sheet bool
	// Magic is the frame magic (DCS1 through DCS5), or "STEP" for a STEP file.
	Magic string
	// ChordMM is the tessellation chord, or zero for a display mesh with held facets.
	// For STEP input it is Limits.STEPChord, or STEPChordMM when that is zero.
	ChordMM float64
	// SenderBound is the sender's claimed boundary bound.
	SenderBound SenderBound
	// Name is the occurrence's name for a body of a STEP assembly, and empty
	// for every other body.
	Name string
	// Color is the colour the STEP assembly states for the body's part, or nil
	// when it states none or the body is not from an assembly. A is always 255.
	Color *color.RGBA
	// Identity is decad's face and edge identity of the body, or nil when
	// decad states none (see Identity).
	Identity *Identity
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
		return decodeSTEP(ctx, data, lim)
	}
	frames, err := splitFrames(data, lim)
	if err != nil {
		return nil, err
	}

	bodies := make([]Body, 0, len(frames))
	frameLimits, remaining := lim, lim.MaxTotalTriangles
	for _, f := range frames {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if lim.MaxTotalTriangles != 0 {
			if remaining == 0 {
				return nil, fmt.Errorf("%w: input exceeds the aggregate triangle limit", ErrLimit)
			}
			frameLimits.MaxTriangles = min(lim.MaxTriangles, remaining)
		}
		b, err := decodeFrame(ctx, f, frameLimits)
		if err != nil {
			return nil, err
		}
		bodies = append(bodies, b)
		if lim.MaxTotalTriangles != 0 {
			remaining -= b.Mesh.Report().Triangles
		}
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

// decodeSTEP hands a STEP file to decad's assembly reader, at the chord
// lim.STEPChord or decad's default. A file without
// assembly structure is one body, exactly as decad.ReadSTEP reads it. An
// assembly gives one body per occurrence, named, coloured and placed as the
// file states; occurrences of one part each get their own placed copy of its
// mesh. decad refuses a mesh over the triangle limit before it allocates the
// triangles, and a structure or surface it cannot read is decad.ErrUnsupported.
func decodeSTEP(ctx context.Context, data []byte, lim Limits) ([]Body, error) {
	chord := STEPChordMM
	opts := []decad.MeshImportOption{
		decad.WithMaxMeshTriangles(lim.MaxTriangles), decad.WithMaxMeshBytes(lim.MaxInputBytes),
	}
	if lim.STEPChord != 0 {
		chord = lim.STEPChord
	}
	asm, err := bodywire.ReadSTEPAssembly(ctx, bytes.NewReader(data), opts...)
	if err != nil {
		return nil, err
	}
	if len(asm.Occurrences) > lim.MaxBodies {
		return nil, fmt.Errorf("%w: assembly has %d parts, limit %d", ErrLimit, len(asm.Occurrences), lim.MaxBodies)
	}
	isAssembly := asm.Name != ""
	type productMesh struct {
		mesh     *decad.MeshBody
		identity *Identity
	}
	products := make(map[*bodywire.STEPProduct]productMesh, len(asm.Products))
	remaining := lim.MaxTriangles
	if lim.MaxTotalTriangles != 0 {
		remaining = min(remaining, lim.MaxTotalTriangles)
	}
	for _, product := range asm.Products {
		if remaining <= 0 {
			return nil, fmt.Errorf("%w: assembly exceeds triangle limit", decad.ErrMeshTooLarge)
		}
		tess, err := product.Body.TessellateTopology(ctx, units.Millimeters(chord),
			decad.WithMaxMeshTriangles(remaining))
		if err != nil {
			return nil, fmt.Errorf("STEP product %q: %w", product.Name, err)
		}
		mesh := tess.Mesh()
		remaining -= mesh.Report().Triangles
		products[product] = productMesh{mesh: mesh, identity: newIdentity(product.Body, tess)}
	}
	var decoded int64
	remaining = lim.MaxTotalTriangles
	bodies := make([]Body, 0, len(asm.Occurrences))
	for _, occ := range asm.Occurrences {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		product := products[occ.Product]
		mesh := product.mesh
		rep := mesh.Report()
		if rep.Triangles > lim.MaxTriangles {
			return nil, fmt.Errorf("%w: body has %d triangles, limit %d", ErrLimit, rep.Triangles, lim.MaxTriangles)
		}
		if lim.MaxTotalTriangles != 0 {
			if rep.Triangles > remaining {
				return nil, fmt.Errorf("%w: assembly exceeds the aggregate triangle limit", ErrLimit)
			}
			remaining -= rep.Triangles
		}
		// Each placed copy stays in memory, so it counts against the decoded total.
		decoded += int64(rep.Vertices+rep.Triangles) * meshEntryBytes
		if decoded > lim.MaxDecodedBytes {
			return nil, fmt.Errorf("%w: decoded meshes are larger than %d bytes", ErrLimit, lim.MaxDecodedBytes)
		}
		b := Body{
			Mesh: mesh, Sheet: occ.Product.Body.IsSheet(), Magic: "STEP", ChordMM: chord,
			SenderBound: SenderBound{Present: false, MM: 0}, Name: "", Color: nil, Identity: product.identity,
		}
		if isAssembly {
			b.Name, b.Color = occ.Name, occ.Product.Color
			if !occ.Placement.Equal(r3.Identity(), 0) {
				if b.Mesh, err = place(ctx, mesh, occ.Placement); err != nil {
					return nil, err
				}
			}
		}
		bodies = append(bodies, b)
	}
	return bodies, nil
}

// meshEntryBytes is the size of one vertex or one triangle of a decad.MeshBody:
// three float64 or three ints.
const meshEntryBytes = 24

// place returns a copy of mesh moved by the rigid transform t.
func place(ctx context.Context, mesh *decad.MeshBody, t r3.Transform) (*decad.MeshBody, error) {
	verts := mesh.Vertices()
	for i, v := range verts {
		verts[i] = t.Apply(v)
	}
	return decad.NewMeshBody(ctx, verts, mesh.Triangles())
}

// decodeFrame hands one frame to decad and tessellates the result.
func decodeFrame(ctx context.Context, frame []byte, lim Limits) (Body, error) {
	wire, err := bodywire.Read(ctx, bytes.NewReader(frame))
	if err != nil {
		return Body{}, err
	}
	body := Body{
		Mesh: nil, Sheet: wire.IsSheet(), Magic: string(frame[:magicLen]), ChordMM: lim.ChordMM,
		SenderBound: SenderBound{Present: false, MM: 0}, Name: "", Color: nil, Identity: nil,
	}
	if bound, ok := wire.SourceBoundaryBound(); ok {
		mm, err := bound.In(units.Millimeter)
		if err != nil {
			return Body{}, err
		}
		body.SenderBound = SenderBound{Present: true, MM: mm}
		body.ChordMM = max(body.ChordMM, mm)
	}

	tess, err := wire.TessellateTopology(ctx, units.Millimeters(body.ChordMM), decad.WithMaxMeshTriangles(lim.MaxTriangles))
	if err != nil {
		return Body{}, err
	}
	mesh := tess.Mesh()
	body.Identity = newIdentity(wire, tess)
	if mesh.Report().Triangles > lim.MaxTriangles {
		return Body{}, fmt.Errorf("%w: body has %d triangles, limit %d", ErrLimit, mesh.Report().Triangles, lim.MaxTriangles)
	}
	body.Mesh = mesh
	if body.Magic == DisplayMeshMagic {
		body.ChordMM = 0
	}
	return body, nil
}
