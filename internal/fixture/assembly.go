package fixture

import (
	"bytes"
	"image/color"
	"slices"
	"testing"
	"time"

	"github.com/lestrrat-3d/decad/export"
	"github.com/lestrrat-3d/r3"
	"github.com/lestrrat-3d/units"
	"github.com/stretchr/testify/require"
)

// AssemblyName is the name of the assembly fixture. Its STEP file is written by
// export.STEPItems, so it is not in [Names]: it has no binary frame and no
// single body.
const AssemblyName = "assembly"

// AssemblyItem is one occurrence of the assembly fixture with the values a
// reader must give back. The bounds are worked out by hand from the part's
// own bounds and the placement, never read from decad.
type AssemblyItem struct {
	// Name is the occurrence's name.
	Name string
	// Part is the catalogue fixture the item places.
	Part string
	// Placement moves the part into the assembly.
	Placement r3.Transform
	// Color is the part's colour, nil for none.
	Color *color.RGBA
	// Min and Max are the placed part's bounds in mm. A curved part's mesh
	// lies inside them by at most the chord.
	Min, Max r3.Vec
}

// AssemblyItems returns the occurrences of the assembly fixture:
//
//   - base-plate: the 40 x 30 x 4 plate with a hole, where it is;
//   - block-left and block-right: one 20 x 10 x 5 box placed twice, at (0, 0, 4)
//     and (20, 20, 4), so they sit on the plate and share one part;
//   - cone-standing: the cone turned 90 degrees about X, so its axis runs up Z, then
//     moved by (60, 15, 0).
//
// The cone's own box is x in [-10, 10], y in [0, 15], z in [-10, 10]. Turning
// 90 degrees about X sends (x, y, z) to (x, -z, y), which gives x in [-10, 10],
// y in [-10, 10], z in [0, 15]; the move then gives the bounds below.
func AssemblyItems(t testing.TB) []AssemblyItem {
	t.Helper()
	move := func(x, y, z float64) r3.Transform {
		tr, err := r3.Translation(r3.Vec{X: x, Y: y, Z: z})
		require.NoError(t, err)
		return tr
	}
	turn, err := r3.Rotation(r3.Vec{X: 1, Y: 0, Z: 0}, units.Degrees(90))
	require.NoError(t, err)
	standing, err := turn.Then(move(60, 15, 0))
	require.NoError(t, err)

	return []AssemblyItem{
		{
			Name: "base-plate", Part: "plate-hole", Placement: r3.Identity(),
			Color: &color.RGBA{R: 200, G: 60, B: 60, A: 255},
			Min:   r3.Vec{X: 0, Y: 0, Z: 0}, Max: r3.Vec{X: 40, Y: 30, Z: 4},
		},
		{
			Name: "block-left", Part: "box", Placement: move(0, 0, 4),
			Color: &color.RGBA{R: 60, G: 160, B: 80, A: 255},
			Min:   r3.Vec{X: 0, Y: 0, Z: 4}, Max: r3.Vec{X: 20, Y: 10, Z: 9},
		},
		{
			Name: "block-right", Part: "box", Placement: move(20, 20, 4),
			Color: &color.RGBA{R: 60, G: 160, B: 80, A: 255},
			Min:   r3.Vec{X: 20, Y: 20, Z: 4}, Max: r3.Vec{X: 40, Y: 30, Z: 9},
		},
		{
			Name: "cone-standing", Part: "cone", Placement: standing,
			Color: nil,
			Min:   r3.Vec{X: 50, Y: 5, Z: 0}, Max: r3.Vec{X: 70, Y: 25, Z: 15},
		},
	}
}

// AssemblyBounds returns the union of the items' hand-computed bounds.
func AssemblyBounds(items []AssemblyItem) (r3.Vec, r3.Vec) {
	lo, hi := items[0].Min, items[0].Max
	for _, it := range items[1:] {
		lo = r3.Vec{X: min(lo.X, it.Min.X), Y: min(lo.Y, it.Min.Y), Z: min(lo.Z, it.Min.Z)}
		hi = r3.Vec{X: max(hi.X, it.Max.X), Y: max(hi.Y, it.Max.Y), Z: max(hi.Z, it.Max.Z)}
	}
	return lo, hi
}

var assemblyBytes []byte

// AssemblySTEP returns the STEP assembly decad writes for [AssemblyItems] with
// export.STEPItems, at the same tolerance and header fields as [STEP]. The
// producer runs once per process; each call returns its own copy.
func AssemblySTEP(t testing.TB) []byte {
	t.Helper()
	stepMu.Lock()
	defer stepMu.Unlock()
	if assemblyBytes != nil {
		return slices.Clone(assemblyBytes)
	}
	items := AssemblyItems(t)
	bodies := map[string]*export.STEPItem{}
	out := make([]export.STEPItem, len(items))
	for i, it := range items {
		// Items of one part share one decad body, so the writer emits one product.
		first, ok := bodies[it.Part]
		if !ok {
			out[i] = export.STEPItem{Name: it.Name, Body: Build(t, it.Part), Placement: it.Placement, Tolerance: units.Value{}, Color: it.Color}
			bodies[it.Part] = &out[i]
			continue
		}
		out[i] = export.STEPItem{Name: it.Name, Body: first.Body, Placement: it.Placement, Tolerance: units.Value{}, Color: it.Color}
	}
	var buf bytes.Buffer
	err := export.STEPItems(t.Context(), &buf, out, units.Millimeters(STEPToleranceMM),
		export.WithSTEPTimestamp(time.Unix(0, 0).UTC()),
		export.WithSTEPName(AssemblyName),
		export.WithSTEPAuthor("decad-viewer"),
		export.WithSTEPOrganization("decad-viewer"),
	)
	require.NoError(t, err)
	assemblyBytes = buf.Bytes()
	return slices.Clone(assemblyBytes)
}
