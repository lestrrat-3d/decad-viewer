package load

import (
	"encoding/binary"
	"fmt"
)

const (
	// DisplayMeshMagic identifies a solid display mesh with held facets.
	DisplayMeshMagic = "DCS5"
	// UnverifiedDisplayMagic identifies a display mesh sent without verification.
	UnverifiedDisplayMagic = "DCS6"

	magicLen = 4
	// analyticHeaderLen is the DCS1 header: magic, compressed length,
	// uncompressed length and a reserved word.
	analyticHeaderLen = 16
	// facetedHeaderLen is the DCS2 through DCS5 header: the DCS1 header plus the
	// sender's float64 bound.
	facetedHeaderLen = 24
)

// headerLen returns the header length for a frame magic, or false for an
// unknown magic.
func headerLen(magic string) (int, bool) {
	switch magic {
	case "DCS1":
		return analyticHeaderLen, true
	case "DCS2", "DCS3", "DCS4", DisplayMeshMagic, UnverifiedDisplayMagic:
		return facetedHeaderLen, true
	}
	return 0, false
}

// IsDisplayMesh reports whether magic identifies a held display mesh.
func IsDisplayMesh(magic string) bool {
	return magic == DisplayMeshMagic || magic == UnverifiedDisplayMagic
}

// splitFrames cuts data into frames by their headers and checks the limits
// that depend only on the headers. It does not decompress anything, so a lying
// length field costs no allocation. Every frame is checked before the first is
// decoded, so a fault in a late frame yields no bodies.
func splitFrames(data []byte, lim Limits) ([][]byte, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: empty input", ErrMalformed)
	}
	var frames [][]byte
	var decoded uint64
	for pos := 0; pos < len(data); {
		rest := data[pos:]
		if len(rest) < analyticHeaderLen {
			return nil, fmt.Errorf("%w: truncated frame header at offset %d", ErrMalformed, pos)
		}
		magic := string(rest[:magicLen])
		hdr, ok := headerLen(magic)
		if !ok {
			return nil, fmt.Errorf("%w: unknown magic %q at offset %d", ErrMalformed, magic, pos)
		}
		if len(rest) < hdr {
			return nil, fmt.Errorf("%w: truncated frame header at offset %d", ErrMalformed, pos)
		}
		compressed := uint64(binary.LittleEndian.Uint32(rest[4:]))
		uncompressed := uint64(binary.LittleEndian.Uint32(rest[8:]))
		if compressed > uint64(len(rest)-hdr) {
			return nil, fmt.Errorf("%w: frame at offset %d declares %d bytes, %d remain",
				ErrMalformed, pos, compressed, len(rest)-hdr)
		}
		if len(frames) >= lim.MaxBodies {
			return nil, fmt.Errorf("%w: more than %d frames", ErrLimit, lim.MaxBodies)
		}
		decoded += uncompressed
		if decoded > uint64(lim.MaxDecodedBytes) {
			return nil, fmt.Errorf("%w: frames declare more than %d decoded bytes", ErrLimit, lim.MaxDecodedBytes)
		}
		end := pos + hdr + int(compressed)
		frames = append(frames, data[pos:end])
		pos = end
	}
	return frames, nil
}
