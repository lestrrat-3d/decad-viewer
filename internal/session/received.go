package session

import (
	"context"
	"time"

	"github.com/lestrrat-3d/decad-viewer/internal/measure"
)

// readTimeout bounds one reading of a received face or edge. decad evaluates
// interval trigonometry on demand, which takes microseconds for a face.
const readTimeout = 5 * time.Second

// reading is one cached reading of a received face or edge. ok is false when
// decad does not measure it, and the readout then falls back to the mesh.
type reading struct {
	q  measure.Quantity
	ok bool
}

// receivedReadings caches decad's readings of one body's faces and edges by
// their position in the body's Identity.
type receivedReadings struct {
	faces map[int]reading
	edges map[int]reading
}

func newReceivedReadings() *receivedReadings {
	return &receivedReadings{faces: map[int]reading{}, edges: map[int]reading{}}
}

// receivedFaceArea returns decad's area of face index of body, and false when
// the body has no identity or decad does not measure the face.
func (s *Session) receivedFaceArea(body, index int) (measure.Quantity, bool) {
	b := s.bodies[body]
	if b.Identity == nil || index < 0 || index >= len(b.Identity.Faces) {
		return measure.Quantity{Value: 0, Bound: 0}, false
	}
	if r, ok := b.received.faces[index]; ok {
		return r.q, r.ok
	}
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	q, err := measure.ReceivedFaceArea(ctx, b.Identity.Faces[index])
	r := reading{q: q, ok: err == nil}
	if ctx.Err() == nil {
		b.received.faces[index] = r
	}
	return r.q, r.ok
}

// receivedEdgeLength is receivedFaceArea for an edge.
func (s *Session) receivedEdgeLength(body, index int) (measure.Quantity, bool) {
	b := s.bodies[body]
	if b.Identity == nil || index < 0 || index >= len(b.Identity.Edges) {
		return measure.Quantity{Value: 0, Bound: 0}, false
	}
	if r, ok := b.received.edges[index]; ok {
		return r.q, r.ok
	}
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	q, err := measure.ReceivedEdgeLength(ctx, b.Identity.Edges[index])
	r := reading{q: q, ok: err == nil}
	if ctx.Err() == nil {
		b.received.edges[index] = r
	}
	return r.q, r.ok
}
