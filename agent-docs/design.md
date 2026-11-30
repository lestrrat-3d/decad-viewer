# Viewer design

Read this file before adding a package, changing a layer's public surface, or changing the data flow.
`agent-docs/testing.md` owns test rules and per-layer test classes. This file owns structure.

## Question router

Navigation only. Sections below own the rules.

| Question | Section |
|---|---|
| What does the viewer do and not do? | Scope |
| Which package owns what? | Package layout |
| How do bytes become pixels? | Data flow |
| What does each layer export? | Public surface |
| Where do coordinates and units change? | Coordinates and units |
| Where do test inputs come from? | Fixtures from decad |
| How is the browser build assembled? | Browser build |

## Scope

The viewer shows solids and sheets that decad wrote with `bodywire.Write`.

- Input: files of one or more concatenated `DCS1`, `DCS2` or `DCS3` frames, where a frame holds one body, or one STEP
  file that decad wrote, which holds one body.
- Output: an interactive WebGL2 view with orbit, pan and zoom.
- Not included: picking, sections, measuring, selection, saving.
- Input that starts with neither a frame magic nor the STEP header is `load.ErrMalformed`. A STEP assembly or a STEP
  surface decad's reader does not support is `decad.ErrUnsupported`.

## Package layout

| Package | Layer | Role |
|---|---|---|
| `internal/load` | L1 | splits frames, enforces limits, calls `bodywire.Read` and `Tessellate` |
| `internal/scene` | L2 | camera, matrices, fit-to-bounds, input events to camera changes |
| `internal/meshprep` | L3 | `decad.MeshBody` to recentred float32 positions, normals, indices, edge segments |
| `internal/drawlist` | L4 | camera and prepared meshes to a plain-value draw list |
| `internal/present/webgl` | L5 | executes a draw list on a WebGL2 context |
| `internal/present/guard` | L5 | recovers panics from JS callbacks and counts them; all GOOS |
| `cmd/decad-viewer` | L5 | wasm program: canvas, DOM events, file input, render loop |
| `cmd/decad-viewer-serve` | tooling | native command: builds the wasm program and serves the page and one `.dcs` file |
| `internal/serve` | tooling | the HTTP server behind `decad-viewer-serve`, stopped by its context |
| `web` | L5 | embedded `index.html` for the page |
| `internal/fixture`, `internal/vtest` | test support | producer fixtures, corpus, bounded comparison helpers |
| `_e2e` | browser tests | nested module, headless Chrome |

L1 to L4 import no `syscall/js` and no cgo. Imports point down the table only: `drawlist` imports `scene` and
`meshprep`; `meshprep` imports `load` for `load.ErrLimit`; `scene` imports nothing from the viewer.

## Data flow

```
bytes --load.Decode--> []load.Body --meshprep.Prepare--> []*meshprep.Mesh --drawlist.NewBuilder--> Builder
                                                                                                       |
DOM events --scene.Scene.Apply--> scene.Scene ------------------------------Builder.Build--> drawlist.DrawList
                                                                                                       |
                                                                                           webgl.Renderer.Draw
```

1. L5 hands the file bytes to `load.Decode`. Decode returns every body or none.
2. L5 calls `meshprep.Prepare` once per body, then `scene.Fit` on the union of the body bounds and
   `drawlist.NewBuilder` on the meshes. These replace the shown scene together.
3. On each frame L5 calls `Builder.Build` with the camera and the framebuffer size, then `Renderer.Draw`.
4. A DOM event becomes a `scene.Event`; `Scene.Apply` changes the camera; L5 requests a new frame.

A failed load leaves the previous meshes and camera in place.

## Public surface

### `internal/load`

- `Decode(ctx, io.Reader, Limits) ([]Body, error)`. Input that starts with `ISO-10303-21;` after white space goes to
  `decad.ReadSTEP` with the triangle and byte limits. Its body has `Magic` `"STEP"`, `ChordMM` `load.STEPChordMM`
  (0.01 mm, fixed by decad), no sender bound, and `Sheet` set when the mesh has boundary edges.
- `Limits{MaxInputBytes, MaxDecodedBytes, MaxTriangles, MaxBodies, ChordMM}` is a value the caller passes.
  `DefaultLimits()` returns the viewer's values.
- `Body{Mesh *decad.MeshBody, Sheet bool, Magic string, ChordMM float64, SenderBound}`. `SenderBound` records the
  bound a `DCS2` or `DCS3` sender claims, and is never presented as proven.
- Errors: `ErrMalformed` for framing faults, `ErrLimit` for limits L1 enforces, decad's sentinels unchanged, and the
  context error.

### `internal/scene`

- `Camera{Projection, Eye, Target, Up, HalfHeight, FovY, Near, Far}`, all float64, millimetres and radians.
- `Mat4` is `[16]float64`, column-major; the translation sits at elements 12 to 14. `Mat4.Mul`, `Mat4.Transform`,
  `Translation`.
- `Camera.View()`, `Camera.Proj(aspect)`, `Camera.ViewProj(aspect)`, `Camera.ToPixel(point, Viewport)`.
- `Scene{Bounds, Camera}` keeps the clip distances around the bounds. `Fit(Bounds, aspect, Projection) Scene`
  frames the bounding sphere; `Scene.SetCamera` replaces the camera and refreshes the clip distances.
- `Scene.Apply(Event, Viewport)` maps drag and wheel events: orbit about world +Z, pan, zoom about the target.
- Non-finite event values are ignored, event deltas are capped, and zoom stays between fixed fractions of the
  bounds radius. Elevation is clamped below the pole, so the basis stays orthonormal.

### `internal/meshprep`

- `Prepare(ctx, *decad.MeshBody, Options) (*Mesh, error)`; `DefaultOptions()` uses a 30 degree crease angle.
- `Mesh{Origin, Min, Max r3.Vec; Positions, Normals []float32; Indices []uint32; EdgeSegments []float32; Degenerate int}`.
  `Origin` is the bounds centre in float64. `Positions` are `float32(vertex - Origin)`.
- At each source vertex the incident triangles join the first group whose normal is within the crease angle of
  theirs. Each group is one output vertex with the area-weighted normal. Edge segments are the boundary edges, the
  edges three or more triangles share, and the edges whose two faces differ by at least the crease angle.
- Zero-area triangles are dropped and counted in `Mesh.Degenerate`. A mesh over `Options.MaxTriangles`, or whose
  extent does not fit in float32, is `load.ErrLimit`.

### `internal/drawlist`

- `Build(scene.Camera, scene.Viewport, []Item) DrawList`, where `Item{Mesh *meshprep.Mesh, Sheet bool}`.
- `DrawList{ClearColor, Buffers, Passes}`. Buffers hold little-endian bytes. Each `Call` carries its own `State`
  (program, back-face culling, two-sided flag, depth test, polygon offset), the attribute layout in bytes, and
  `Uniforms`: the model-view-projection matrix and the model-view 3x3 as column-major float32, the light
  direction, the colours and the shading factors.
- Pass `surfaces` draws indexed triangles with polygon offset and depth test. Pass `edges` follows with lines and
  depth test. Solids cull back faces; sheets do not and set the two-sided flag.
- The shading model is `base.rgb * (Ambient + Diffuse * max(dot(n, LightDir), 0))` with `n` in view space. A
  sheet seen from behind uses the flipped normal and `SheetBackColor`.

### `internal/present/webgl`

- `New(canvas js.Value, preserveDrawingBuffer bool) (*Renderer, error)`, `Renderer.Draw(drawlist.DrawList) error`,
  `Renderer.Size()`, `Renderer.Pixels()` and `Renderer.Info()`.
- `Draw` uploads a buffer once per address: a draw list that shares buffers with the previous one (see
  `drawlist.Builder`) uploads nothing.
- It holds no geometry, camera or picking math.

### `internal/present/guard`

- `Guard.Do(fn) string` runs `fn`, recovers a panic, counts it and returns the panic text; `Guard.Panics()` returns
  the count.

### `cmd/decad-viewer`

- Registers `globalThis.decadViewer.load(Uint8Array)` (frames or STEP), a promise for `{bodies}` that rejects with the error text.
- A failed load leaves the previous meshes and camera in place.
- Pointer drag orbits, shift-drag or a non-primary button pans, and the wheel zooms about the target.

## Coordinates and units

- Lengths are millimetres. World axes are decad's; +Z is up.
- L1 to L3 keep float64. The only float32 conversions are in `meshprep` (positions, normals) and `drawlist`
  (matrices and colours).
- The GPU receives positions relative to `Mesh.Origin`, and a matrix that includes the translation by `Origin`.
  The matrix product is formed in float64 before the conversion.
- L5 converts CSS pixels to framebuffer pixels with `devicePixelRatio`. It does nothing else with coordinates.

## Fixtures from decad

- `fixture.Wire(t, name)` builds the body with decad and writes it with `bodywire.Write` at a fixed verification
  tolerance. `fixture.STEP` stays for the corpus and its drift check.
- The committed corpus holds one `.dcs` and one `.step` file per fixture under `current/`. L1 decodes the `.dcs`
  files; STEP files are kept only to detect writer changes in decad.
- `sheet-open` is the catalogue's sheet body. It writes `DCS3`. `cone` writes `DCS2`.
- The demo and the browser tests read the committed `.dcs` files from disk. Neither imports `internal/fixture`.

## Browser build

- `GOOS=js GOARCH=wasm go build ./cmd/decad-viewer` produces the program, which needs a canvas with id `view`. `wasm_exec.js` comes from
  `$(go env GOROOT)/lib/wasm/`.
- Under build tag `e2e` the program registers `globalThis.decadViewerTest` (see `agent-docs/testing.md`, "L5
  contract"). The default build registers nothing and does not keep the drawing buffer after presenting.
- Every JS callback the program registers runs inside `Guard.Do`. A panic adds one to the panic counter, and a
  promise-returning callback rejects with the panic text.
- `go run ./cmd/decad-viewer-serve -body <file.dcs>` builds the program into a temporary directory and serves the
  page, `wasm_exec.js`, the program and the body file at `/body.dcs` on the given address.
