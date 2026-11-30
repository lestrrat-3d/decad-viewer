# decad-viewer

A viewer for solids and sheets built with [decad](https://github.com/lestrrat-3d/decad).

The viewer reads decad's read-only binary body interchange and STEP output.
It lives in its own repository so that decad stays a library with no
rendering or UI dependencies. It is Go compiled to WebAssembly, drawing with WebGL2.

## Run it

From the repository root, with Go installed:

```
go run ./cmd/decad-viewer-serve \
  -body internal/fixture/testdata/corpus/current/plate-hole.dcs \
  -body internal/fixture/testdata/corpus/current/cylinder-rotated.step
```

The command builds the browser program, serves the page and prints its address. Open it in a recent Chrome.
`-body` may be given any number of times, and not at all: the page then starts empty. `-addr` sets the listen
address (default `127.0.0.1:8080`).

The committed corpus under `internal/fixture/testdata/corpus/current/` holds a `.dcs` and a `.step` file for each
test body: `box`, `plate-hole`, `cylinder-rotated`, `cavity`, `cone` and the open sheet `sheet-open`.

## What it does

Input

- Binary frames written by decad's `bodywire.Write` (`.dcs`, one or more bodies per file) and STEP files written by
  decad's `export.STEP` (`.stp` or `.step`, one body per file). A STEP assembly is refused.
- Open replaces the scene, Add appends. Drag files onto the page to open them, hold Shift to add. Several bodies can be
  open together. Files are limited to 128 MiB and 2 million triangles per body.

Camera

- Drag orbits. Shift-drag, middle-drag or right-drag pans. The wheel zooms about the cursor.
- Touch: one finger orbits, two fingers pinch-zoom and pan. Trackpad: two-finger scroll pans, pinch zooms.
- Standard views (front, back, left, right, top, bottom, iso), fit all, fit selection, perspective or orthographic.
- Keys: 1 to 7 views, F or Home fit, Z fit the selection, P projection, arrows orbit, Shift plus arrows pan, plus and
  minus zoom, M display mode, C section, D distance tool, Escape clears the selection and measured points.

Selection

- The cursor highlights what a click would select. A click selects the edge within 6 px, else the face under the
  cursor. The Pick menu limits it to faces, edges or bodies. Shift or Ctrl adds to the selection, a click on nothing
  clears it. The panel lists the selection.
- A mesh has no source faces, so a face is a connected patch of triangles that meet at less than 30 degrees, and an
  edge is a run of feature segments. A tangent fillet is part of its neighbours' face.

Appearance

- Shaded with edges, shaded, wireframe (every triangle edge) and hidden line.
- A colour and a visibility checkbox per body, "only" to isolate a body, a remove button, and the background colour.

Section

- A clip plane perpendicular to X, Y or Z with an offset slider and a flip. Solids get a flat cap where the plane
  cuts them, with the right shape for bodies with cavities. Sheets are only clipped.

Measuring

- Distance: toggle the tool, click two points (a corner of an edge within 8 px is snapped to). The panel gives the
  distance and its components, with the tessellation bound.
- Selected faces read their area, selected edges their length, selected bodies their bounds, area, volume, mass at a
  density you set (default 1 g/cm³), centre of mass and inertia tensor.
- Every reading says where it comes from. Area and volume of a body, and its bounds, are decad's own reading of the
  mesh with decad's bound. Face area, edge length, centre and inertia are computed from the mesh: decad's public API has
  no such reading for a mesh body. They are exact for planar faces and straight edges, and for curved ones are under the
  true value by about chord/radius. A sheet has no volume or mass.

Output

- Screenshot saves the frame as a PNG. Save view writes the camera, display mode, section, background and each body's
  colour and visibility as JSON. Load view (or dropping the `.json` file) restores it onto bodies of the same names.

## Layout

| Path | Role |
|---|---|
| `cmd/decad-viewer` | the WebAssembly program: canvas, DOM events, file bytes |
| `cmd/decad-viewer-serve` | builds the program and serves the page and body files |
| `web/index.html` | the page: toolbar, panel and status line, plain HTML and CSS |
| `internal/load` | decoding of frames and STEP, with limits |
| `internal/meshprep` | meshes for the GPU: normals, feature edges, faces and edge chains |
| `internal/scene`, `internal/pick` | camera and picking |
| `internal/drawlist`, `internal/present` | backend-neutral draw lists and the WebGL2 renderer |
| `internal/session` | the state that input, commands and the page drive |
| `internal/measure`, `internal/output` | readings and PNG export |
| `agent-docs/design.md`, `agent-docs/testing.md` | design and test rules |

## Tests

```
go test ./...
go vet ./...
golangci-lint run
GOOS=js GOARCH=wasm go vet ./...
```

The browser tests are a separate module under `_e2e` and need Chrome:

```
CHROME_BIN=/path/to/chrome go -C _e2e test ./...
```

## License

[PolyForm Noncommercial 1.0.0](LICENSE).
