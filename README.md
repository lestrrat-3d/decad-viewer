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
`-body` takes a `.dcs` or `.step` file and may be given any number of times, and not at all: the page then starts
empty. `-addr` sets the listen address (default `127.0.0.1:8080`). The command compiles `./cmd/decad-viewer`, so it
must run from inside the module.

The committed corpus under `internal/fixture/testdata/corpus/current/` holds a `.dcs` and a `.step` file for each
test body: `box`, `plate-hole`, `cylinder-rotated`, `cavity`, `cone` and the open sheet `sheet-open`.

## What it does

Input

- Binary frames written by decad's `bodywire.Write` (`.dcs`, one or more bodies per file) and STEP files written by
  decad's `export.STEP` (`.stp` or `.step`, one body per file). A STEP assembly is refused.
- Open replaces the scene, Add appends. Drag files onto the page to open them, hold Shift to add. Several bodies can be
  open together. A file over 128 MiB, a file with more than 64 bodies, a body over 2 million triangles, or frames
  that decompress to more than 256 MiB in total are refused, and the scene stays as it was.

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

## SpaceMouse

The panel's SpaceMouse block reads a 3Dconnexion SpaceMouse straight from the page with WebHID, with no helper
program. It needs a Chromium-based browser (Chrome, Edge) and a page served over https or from `localhost`, and
the browser asks you to pick the device each time the permission is new. The page decodes reports in Go
(`internal/spacemouse`).

The block is a diagnostic: it lists the paired device, shows the report layout the browser read from the device,
and logs live reports with their bytes and decoded values. Nothing moves the camera yet.

The 3DxWare driver may hold the device, and then WebHID opens it but receives no reports. The block says so after
three seconds of silence. Try the device with the driver running and with it exited (tray icon, Exit), and over
Bluetooth and over the receiver:

1. Open the viewer on `localhost` in the browser and find SpaceMouse in the panel.
2. Click Connect and choose the SpaceMouse in the browser's prompt.
3. Push, tilt and press the device. The state line says "receiving data" and the live log fills when it works.
4. If the state says no data has arrived, exit 3DxWare from its tray icon and click Connect again.
5. Click Copy diagnostics and keep the text. It holds the vendor and product ids, the report layout and the last
   reports, for each of the four cases (driver on or off, Bluetooth or receiver).

If the driver blocks WebHID and has to stay on, the alternative is 3Dconnexion's own web interface, 3DconnexionJS,
which needs the 3DxWare driver and the SDK from 3Dconnexion's developer area under its licence. The viewer does not
include it.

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
| `internal/spacemouse` | decoding of SpaceMouse HID reports, and the model table |
| `internal/serve` | the HTTP server behind `decad-viewer-serve` |
| `internal/fixture`, `internal/vtest` | test fixtures built with decad, the committed corpus, bounded comparison helpers |
| `_e2e` | browser tests, a separate module |
| `agent-docs/design.md`, `agent-docs/testing.md` | design and test rules |

## Known limits

- Face and edge readings are approximate. A decoded mesh carries no face identity, so the viewer groups triangles
  into faces and chains feature segments into edges, and face area and edge length come from the mesh.
- A section has a flat cap but no outline, so the viewer reports no section area or perimeter.
- STEP files are read at a fixed 0.01 mm chord. There is no assembly reader: a STEP assembly is refused.
- The browser tests run only in headless Chrome on a software renderer (SwiftShader). The viewer has also been run
  in the owner's desktop browser, which is the only hardware-rendered run.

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

CI (`.github/workflows/ci.yml`) runs on pushes to `main`, on pull requests and on dispatch, in five jobs:

- `test`: `go build` and `go test` on Ubuntu, Windows and macOS, plus `go test -race` on Ubuntu.
- `wasm`: builds `./cmd/decad-viewer` for `js/wasm` and runs `go test ./internal/...` under wasm.
- `browser`: the `_e2e` tests in headless Chrome.
- `golangci-lint`: golangci-lint and `go vet`, for the root module, for `js/wasm` and for `_e2e`.
- `verify`: `go mod tidy` in both modules must leave no diff.

`.github/workflows/fuzz.yml` runs weekly (Monday 03:00 UTC) and on dispatch. It fuzzes `FuzzLoadWire`,
`FuzzLoadSTEP`, `FuzzCameraEvents`, `FuzzMeshPrep`, `FuzzPick`, `FuzzSessionInput`, `FuzzRestoreView` and `FuzzDecode`
for 10 minutes each, and uploads the reproducers of a failing target as an artifact.

## License

[PolyForm Noncommercial 1.0.0](LICENSE).
