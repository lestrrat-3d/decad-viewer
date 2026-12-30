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

- Input: files of one or more concatenated `DCS1` through `DCS5` frames, where a frame holds one body, or one STEP
  file that decad wrote, which holds one body or a single-level assembly of named, placed and coloured parts, each
  shown as a body. `load.DefaultLimits()` caps a file at 128 MiB, the decoded payload at
  256 MiB, a file at 128 bodies and a body at 2 million triangles.
- Output: an interactive WebGL2 view with orbit, pan, zoom to the cursor, standard views, fit, keyboard shortcuts,
  and touch and trackpad gestures; picking of bodies, faces and feature edges with hover, selection, highlight and
  a selection list; display modes (shaded, shaded with edges, wireframe, hidden line), a colour and visibility per
  body, the background colour, and several bodies from several files; up to six clip planes, each perpendicular to a
  world axis with an offset and a flip, that keep the part all of them keep, with a capped cross-section for solids, the exact area
  and perimeter of each plane's cut of each visible solid body with decad's bounds, the cut's outline drawn on the plane,
  and an animated offset that sweeps a plane through the scene bounds; an exploded view that moves each
  body away from the scene centre by a factor.
- Measuring: the distance between two clicked points (snapped to a corner within 8 px), the area of a selected face, the
  length of a selected edge, and a selected body's bounds, area, volume, mass, centre and inertia.
- Output: a PNG screenshot of the frame, and the view state saved as JSON and restored: camera, display mode,
  background, pick mode, section, and each body's visibility and colour.
- A face and an edge are decad's when decad states them (`load.Identity`): the faces and edges of a `DCS1` frame, a
  labelled `DCS2` frame, a `DCS4` frame or a STEP product. A body with none (a `DCS5` display mesh, legacy `DCS3` sheet or an
  unlabelled faceted record) has faces that are connected sets of triangles meeting at less
  than the crease angle and edges that are chains of feature segments (see `meshprep`).
- Input that starts with neither a frame magic nor the STEP header is `load.ErrMalformed`. A nested STEP assembly or a STEP
  surface decad's reader does not support is `decad.ErrUnsupported`.

## Package layout

| Package | Layer | Role |
|---|---|---|
| `internal/load` | L1 | splits frames, enforces limits, calls `bodywire.Read` and `Tessellate` |
| `internal/scene` | L2 | camera, matrices, fit-to-bounds, input events to camera changes |
| `internal/output` | above L5 data | PNG encoding of a read-back frame |
| `internal/measure` | above L3 | readings of bodies, faces, edges, points and section cuts, with their bounds and where they come from |
| `internal/pick` | L2 | BVH ray picking of triangles, and the nearest feature edge to a pixel |
| `internal/meshprep` | L3 | `decad.MeshBody` to recentred float32 positions, normals, indices, edge segments |
| `internal/drawlist` | L4 | camera and prepared meshes to a plain-value draw list |
| `internal/session` | above L4 | loaded bodies, scene, input gestures, shortcuts and commands; the one owner of viewer state |
| `internal/present/webgl` | L5 | executes a draw list on a WebGL2 context |
| `internal/present/guard` | L5 | recovers panics from JS callbacks and counts them; all GOOS |
| `cmd/decad-viewer` | L5 | wasm program: canvas, DOM events, file input, render loop |
| `cmd/decad-viewer-serve` | tooling | native command: builds the wasm program and serves the page, the `.dcs` and `.step` files named by `-body`, and the sample scenes |
| `internal/spacemouse` | input device | decodes 3Dconnexion HID input reports and holds the model table; all GOOS, no `syscall/js` |
| `internal/serve` | tooling | the HTTP server behind `decad-viewer-serve`, stopped by its context |
| `internal/remote` | tooling | versioned command validation, the renderer lease, uploads, results, and HTTP event streams |
| `web` | L5 | embedded `index.html`: the app bar, toolbar, panel or sheet, canvas and status line |
| `internal/fixture`, `internal/vtest` | test support | producer fixtures, corpus, bounded comparison helpers |
| `_e2e` | browser tests | nested module, headless Chrome |

L1 to L4 and `session` import no `syscall/js` and no cgo. Imports point down the table only: `session` imports
`load`, `meshprep`, `scene`, `pick` and `drawlist`; `pick` imports `scene` and `meshprep`; `drawlist` imports `scene` and `meshprep`; `meshprep` imports `load` for
`load.ErrLimit`; `scene` imports nothing from the viewer.

## Data flow

```
bytes --load.Decode--> []load.Body --Session.Load (meshprep.Prepare, scene.Fit, drawlist.NewBuilder)--> Session
                                                                                                          |
DOM events --Session.Pointer, Wheel, Key, Command--> scene.Scene (camera)                                 |
                                                                                    Session.Frame --> drawlist.DrawList
                                                                                                          |
                                                                                              webgl.Renderer.Draw
```

1. L5 hands the file bytes to `load.Decode`. Decode returns every body or none.
2. L5 calls `Session.Load`, which prepares every mesh, fits the camera to the union of the body bounds and lays out
   the draw buffers. These replace the shown scene together.
3. On each frame L5 sets the framebuffer size on the session, calls `Session.Frame` and then `Renderer.Draw`.
4. A DOM event becomes a `session` event value in framebuffer pixels; the session changes the camera; L5 requests a
   new frame. The page's buttons call `Session.Command`.

A failed load leaves the previous meshes and camera in place.

## Public surface

### `internal/load`

- `Decode(ctx, io.Reader, Limits) ([]Body, error)`. Input that starts with `ISO-10303-21;` after white space goes
  to `bodywire.ReadSTEPAssembly`. Each distinct product is tessellated once with `TessellateTopology` at the STEP
  chord, giving its mesh and received faces and edges. The reader's errors are returned without a mesh fallback.
  Each body has `Magic` `"STEP"`, `ChordMM` `Limits.STEPChord` (0.01 mm, `load.STEPChordMM`, when that is zero),
  no sender bound, and the received product's `Sheet` flag.
  A file without assembly structure is one body, with the mesh `decad.ReadSTEP` gives and no name or colour. An
  assembly is one body per occurrence: `Name` is the occurrence's name, `Color` is its part's colour (nil when the file
  states none), and the mesh is the part's mesh moved by the occurrence's placement into a new `decad.MeshBody`, so
  occurrences of one part each own a copy. More occurrences than `MaxBodies`, or placed meshes that add up to more
  than `MaxDecodedBytes` (24 bytes per vertex and per triangle), are `ErrLimit`; `MaxTriangles` is decad's one budget
  across the parts.
- `Limits{MaxInputBytes, MaxDecodedBytes, MaxTriangles, MaxBodies, ChordMM, STEPChord}` is a value the caller passes.
  `DefaultLimits()` returns the viewer's values. `ChordMM` must lie in `[MinChordMM, MaxChordMM]` (0.0005 to 10 mm),
  else `ErrLimit`. It applies to wire frames only. `STEPChord` is the chord for STEP input, single body or assembly,
  passed to `TessellateTopology`; zero keeps 0.01 mm and any other value has the same range and error.
- `Body{Mesh *decad.MeshBody, Sheet bool, Magic string, ChordMM float64, SenderBound, Name string, Color *color.RGBA,
  Identity *Identity}`. `Identity` is nil when decad states no faces. `SenderBound` records the
  bound a `DCS2` through `DCS5` sender claims. For a `DCS5` display mesh, `ChordMM` is zero and measurements
  describe the held mesh. The viewer labels the boundary bound as the sender's claim.
- `Identity{Faces []*bodywire.Face, Edges []*bodywire.Edge, TriFace []int32, EdgeVerts [][]int, Seam []bool}` is decad's
  face of every mesh triangle (a position in `Faces`) and the mesh vertices along every edge from `Tessellation`, with
  `Edge.IsSeam`. A wire frame is tessellated with `TessellateTopology`, whose mesh equals `Tessellate`'s.
- Errors: `ErrMalformed` for framing faults, `ErrLimit` for limits L1 enforces, decad's sentinels unchanged, and the
  context error.

### `internal/scene`

- `Camera{Projection, Eye, Target, Up, HalfHeight, FovY, Near, Far}`, all float64, millimetres and radians.
- `Mat4` is `[16]float64`, column-major; the translation sits at elements 12 to 14. `Mat4.Mul`, `Mat4.Transform`,
  `Translation`.
- `Camera.View()`, `Camera.Proj(aspect)`, `Camera.ViewProj(aspect)`, `Camera.ToPixel(point, Viewport)`.
- `Scene{Bounds, Camera}` keeps the clip distances around the bounds. `Fit(Bounds, aspect, Projection) Scene`
  frames the bounding sphere; `Scene.SetCamera` replaces the camera and refreshes the clip distances.
- `ExplodeOffsets(centres, sceneCentre, factor, axis) []r3.Vec` returns each body's displacement: `factor * (c - C)`, or
  with an axis only its component along it. The factor is clamped to `[0, MaxExplodeFactor]` (4); a non-finite factor
  or centre, or a zero axis, gives no displacement. `Bounds.Shift` moves a box.
- `Scene.Apply(Event, Viewport)` maps drag and wheel events: orbit about world +Z, pan, zoom about the target, and
  `EventZoomAt`, which zooms about the cursor pixel `Event.X, Event.Y`.
- `Scene.ZoomAt(factor, x, y, vp)` keeps the point of the target plane under the cursor in place, orthographic or
  perspective. A cursor more than four viewports from the centre is clamped.
- `Scene.SetPreset(ViewPreset, aspect)` frames the whole scene from front, back, left, right, top, bottom or iso.
  Front looks along +Y with +X right; top looks down -Z with +X right and +Y up.
- `Scene.Fit(aspect)` and `Scene.FitBounds(Bounds, aspect)` reframe along the current view direction.
  `Scene.SetProjection` switches projection and keeps the apparent size of the target plane.
- `Camera.Ray(x, y, Viewport) (Ray, bool)` is the pixel's world ray, built from the basis and field of view
  independently of the projection matrix.
- Non-finite event values are ignored, event deltas are capped, and zoom stays between fixed fractions of the
  bounds radius. Elevation is clamped below the pole, so the basis stays orthonormal.

### `internal/output`

- `PNG(width, height, rgba) ([]byte, error)` encodes rows top-down RGBA to PNG. A size that is not positive, is over
  `MaxPixels` (2^27) or does not match the byte length is `ErrSize`.

### `internal/measure`

- `Measure(*decad.MeshBody) (Body, error)`: exact `Min` and `Max`; `Area` and `Volume` as decad reads them with
  decad's bound (`HasVolume` is false for an open or inside-out mesh); `Closed`, `Shells`.
- `BodyClearance(ctx, a, b *decad.MeshBody) (Clearance, error)` is `MeshBody.Clearance`: `Distance` in mm with decad's
  bound (zero when the regions share a point, including one inside the other), the closest points `A` on `a` and `B` on
  `b` in mm (one point at distance zero) and `OffSurface`, the rounding of a witness that no float holds exactly. A mesh
  that is not closed is `decad.ErrNotSolid`; work past decad's ceiling is `decad.ErrUnsupported`.
- `MassProperties(ctx, *decad.MeshBody, density g/cm³) (Mass, error)` is `MeshBody.MassProperties`: `Mass` in g, the
  centre in mm and the inertia tensor about it in g·mm² (mixed entries with the physical sign), each with decad's bound.
  They describe the mesh's enclosed region, so they differ from the source solid by the tessellation, by about
  chord/radius. A mesh that is not a closed outward solid is `decad.ErrNotSolid`. decad cannot prove the inertia tensor
  of some meshes positive (a rotated cylinder at 0.06 mm chord or coarser) and returns `decad.ErrUnsupported`; the
  session then shows `MassGrams(volume, density)` and no centre or inertia.
- `ReceivedFaceArea(ctx, *bodywire.Face)` and `ReceivedEdgeLength(ctx, *bodywire.Edge)` give decad's area and length of a
  received face or edge with decad's bound; they do not depend on the chord. `SurfaceName` names a surface kind. A face
  or edge decad does not measure (`decad.ErrUnsupported`) is read from the mesh instead.
- `FaceArea(mesh, triangles)` and `ChainLength(mesh, segments)` are the tessellation's area and polyline length, the
  readings of a body without identity: under the source's by about chord/radius for curved faces and edges and exact
  for planar faces and straight edges.
  `Between(a, b)` is the delta and length of two points, and `MassGrams(volume, density)` at g/cm³.
- `CutSection(ctx, *decad.MeshBody, axis, offset) (Section, error)` calls `MeshBody.Section` with the plane
  perpendicular to the world axis (`PlaneFrame`: normal +axis, so the cut does not depend on the side a plane keeps).
  `Section` holds `Area` (holes negative) and `Perimeter` (every loop) as `Quantity` with decad's bounds, the number of
  `Loops`, `Regions` and `Holes` from `SectionOutline.Regions`, and `Segments`, the outline of the regions as world mm
  line segments. When decad cannot group the loops because they touch (`ErrUnsupported`), `RegionsErr` is set, the counts
  are zero and `Segments` are the raw loops; the readings stand. A mesh that is not a closed solid is
  `decad.ErrNotSolid`. A plane that misses gives zero readings and no segments.
- Every reading the page shows carries its source: `decad` (decad's reading with its bound), `mesh` (computed here),
  or `points` (from picked points, within the tessellation chord of the source surface at each).

### `internal/pick`

- `NewIndex([]*meshprep.Mesh) *Index`: one BVH per mesh. `Index.Ray(scene.Ray, Filter) (Hit, bool)` returns the
  nearest triangle; equal distances go to the lower body, then the lower triangle. `Hit{Body, Triangle, Face, T,
  Point}`. `RayBrute` tests every triangle and exists to check the BVH. The ray direction is normalised; an origin
  beyond 1e9 mm or a non-finite value hits nothing.
- `Index.Edge(camera, viewport, x, y, tolPx, surfaceDepth, slack, Filter) (EdgeHit, bool)` returns the visible
  feature edge segment nearest to the pixel within `tolPx`. An edge deeper than `surfaceDepth+slack` is hidden.
  Edges within a quarter pixel of each other are ordered by depth.
- `Index.Vertex(...)` returns the feature edge end nearest to a pixel, visible and unclipped: the corner a
  measurement snaps to.
- `Index.WithOffsets(offsets)` returns an index that shares the BVHs and places body i at its mesh placement plus
  `offsets[i]`. Rays, edges and vertices use the displaced world coordinates; nothing is rebuilt.
- `Index.RayClip(ray, filter, *Clip)` ignores hits on the cut-away side of a plane and goes on to the surface behind;
  `Hit.Back` says the ray met the triangle from behind. `Edge` skips segments with both ends cut away.

### `internal/session`

- `New()`, `SetViewport`, `Load(ctx, []load.Body, names)` and `Add`, which appends and refits, `Frame() drawlist.DrawList`, `Camera`, `SetCamera`,
  `Bodies`, `State`. A failed `Load` leaves the previous scene and camera in place; a successful one keeps the
  projection.
- `Navigate(Navigation) bool` moves the camera by one step of six-axis device motion (orbit radians, pan in view
  heights, zoom octaves about the centre) through the scene events of a drag and a wheel step, so their limits apply.
- `Pointer(PointerEvent)`: one pointer orbits, or pans with shift or a non-primary button; two touches pinch-zoom
  about their midpoint and pan with it. Positions are framebuffer pixels.
- `Wheel(WheelEvent)`: ctrl plus wheel is a pinch and zooms about the cursor. A pixel-mode delta that has a horizontal
  part, is fractional or is under 50 px is a trackpad scroll and pans. Other wheel events zoom about the cursor.
  Deltas are CSS pixels and `PixelScale` converts a scroll pan to framebuffer pixels.
- `Key(KeyEvent) bool`: 1 to 7 front, back, left, right, top, bottom, iso; f or Home fit; p toggles the projection;
  arrows orbit 15 degrees, with shift they pan; plus and minus zoom about the centre. Keys held with ctrl, alt or meta
  return false.
- A face label names its surface kind: `box.dcs: face 3 (cylinder)`. A face's readout is `area` and an edge's is `length`,
  from decad with its bound and source `decad`; a face or edge without identity, or one decad does not measure, reads
  from the mesh with source `mesh`. Readings are cached per body and take at most five seconds each.
- A click is a primary-button press and release (or a one-finger tap) that moves under 4 px and is not part of a
  two-finger gesture. It selects under the pick mode `auto` (the edge within 6 px, else the face), `body`, `face` or
  `edge`; shift, ctrl or meta toggles instead of replacing, and a click on nothing clears. The cursor of a pointer that
  is not down is the hover, resolved once per frame. `LastPick` is the triangle the last click met and what it
  selected. Key `z` fits the selection and `Escape` clears it.
- `Frame` adds overlays: a hovered item that is not selected in the hover colour, and each selected item in the
  selection colour. A face or body is its triangles tinted at the colour's alpha; an edge is thick lines.
- Each body has a `Color` and a `Visible` flag; new bodies take the next `palette` colour. A hidden body is not drawn
  and not picked. `Remove` drops a body and renumbers or drops the selection items that name later bodies. The key `m`
  cycles the display mode.
- The distance tool (`measure distance`, key `d`) takes clicks as points instead of selecting: a corner of a feature
  edge within 8 px, else the surface point under the cursor. The third click starts again, Escape clears. Its markers
  and line are a segment overlay on top. `State.Readouts` lists, for the distance, for a pair of bodies and for each selected item, rows of
  `{name, value, unit, bound, source, note}`; a body's mass, centre and inertia are decad's `MassProperties` at the density set with `density` (default 1 g/cm³), source `decad` with its bound, cached per body and density; when decad refuses, a `centre and inertia unavailable` row carries decad's text.
- Body clearance. When the selection is exactly two whole bodies, or the distance tool's two points lie on different
  bodies, and both are visible closed solids, `State.Readouts` adds `clearance: <a> ↔ <b>` with rows `distance`, `a x`,
  `a y`, `a z`, `b x`, `b y`, `b z` (mm, source `decad`, the distance with decad's bound, the points with `OffSurface`)
  and `off surface` when that is above zero. The readout is of the bodies' meshes, so the exploded view keeps it. `Frame`
  draws the closest-point segment and a marker at each end in their own colour (`Call.Item` is -1), except while
  exploded. Readings are cached by the pair of meshes and take at most 20 seconds; a failure is a row `error` with
  decad's text. The distance tool's own readout stays the distance of the two clicked points.
- The section is up to `drawlist.MaxSections` (6) planes, each perpendicular to x, y or z at an offset (clamped to the
  scene bounds along the axis); the part with coordinate at most the offset stays, or at least it when flipped, and the
  kept part is what every plane keeps. `section-add <axis>` adds a plane and makes it current; `section-select`,
  `section-remove` and `section-animate <on|off|toggle>` act on planes, and `section-axis`, `section-offset` and
  `section-flip` change the current plane. `State.Section` is the current plane; `State.Planes` lists all. An
  animated plane sweeps its axis's range there and back, `SweepSeconds` (4) each way, as a triangle wave of time from
  where it stands. `Advance(dt)` moves the animated planes by the time since the last frame (at most one second a
  step, nothing while the section is off) and reports whether to draw again; `Animating` says whether to keep asking
  for frames. A click whose ray meets the inside of a cut solid is a click on the cap and selects nothing. The key `c`
  toggles the section.
- Section readings. `State.SectionReadings` has one `SectionReading` per plane and visible solid body, empty while the
  section is off or exploded; a sheet has none. A reading is `ready` (rows `section area` in mm² and `section
  perimeter` in mm, source `decad`, with decad's bound, and `Loops`, `Regions` and `Holes`), `pending`, `unavailable`
  (the mesh is not a closed outward-wound solid) or `error`. Cuts are cached by body mesh, axis and exact offset, at
  most 96, oldest first, so a plane that returns to an offset reads the cached cut. A body of at most `SyncTriangles`
  (50,000) is cut inside `State` and `Frame`, a few milliseconds, so readings and outline follow a dragged slider or an
  animated plane. A larger body is `pending` until `SettleSection(ctx)`, which the page calls 200 ms after the state
  last changed; it does nothing while a plane animates, stops at a cancelled context and keeps what it read.
  `SectionPending` says whether a cut waits. The outline overlays of read cuts are part of `Frame`.
- The exploded view is `explode <factor>` and `explode-axis <radial|x|y|z>`. The session keeps a factor and an axis,
  derives the offsets from the bodies' bounds centres, and gives them to the pick index and the draw style. Mesh data
  is not changed. The scene bounds and the clip distances follow the displaced bodies; the section range stays the
  assembled bounds. The camera is not moved: Fit frames the exploded scene.
- A factor above zero is the exploded mode (`Exploded()`, `State.Explode.Active`), and the mode is a special mode: what
  assumes the assembled scene is off, and nothing is cleared, so leaving it (`explode 0`, key `e`, or the banner's exit
  button) brings every tool back as it was. In the mode the measure commands, the section commands, the keys `d` and
  `c`, the section's cuts, caps and sweep (`Animating` is false, `Advance` does nothing), the distance tool's clicks
  (a click selects), its markers and readout, and a body's position rows (bounds and centre) are unavailable. A
  refused command is `ErrCommand` wrapping `ErrExploded`. The measured points, the tool, the planes and their
  animation state are kept and reported unchanged. Picking, selection, highlights, the camera, density and the
  size, area, volume, mass and inertia readings work as usual. The mode is saved with the view, since it is the
  factor; the section and the measure tool are saved as they are, also in the mode. The page shows a banner with an
  exit button and disables the controls the mode turns off.
- `HoverInfo() (HoverInfo, bool)` reads what the last `Frame` found under the cursor: the surface point in world mm
  as drawn (displaced with an exploded body), and the body, face or edge the pick mode names, with a label. It does no
  picking: `Frame` resolves the hover once, again when the camera moved under a resting cursor and no pointer is down.
  It is empty with the cursor off the canvas or a pointer down. `HoverJSON()` is the same as
  `{"point": [x, y, z] or null, "label"}`, or empty.
- Undo and redo (`history.go`, `history_parts.go`). A step is one edit of tracked scene state. `Tracked` is
  `Snapshot() any`, `Restore(any)` and `Same(a, b any) bool`; a snapshot never changes after it is returned. The
  session tracks, in restore order, `bodies` (removal, colour, visibility), `explode`, `selection`, `appearance`
  (display mode, background), `section` (on, planes, current plane) and `measure` (tool, points, density). The
  camera is not tracked.
- `Session.TrackState(name, Tracked) error` registers another part (`ErrTrack` for an empty or repeated name or a nil
  part). Parts restore in registration order, so a part that depends on another registers after it. A step recorded
  before a part was registered leaves that part alone. A feature whose state changes outside `Command`, `Pointer` and
  `Key` wraps the change in `Session.Recorded(label, key, fn)`. `Undo`, `Redo`, `ClearHistory` and `SetClock` are the
  rest of the surface.
- What records: every `Command` except the camera commands, `save-view` and `pickmode`; a pointer release (a click);
  the keys d, c, m and Escape. A `Recorded` call that changes no part adds no step and one that does clears the redo
  stack. At most `MaxHistory` (100) steps are kept. Repeated edits with the same non-empty key within
  `CoalesceWindow` (750 ms) are one step: `section-offset`, `explode`, `background`, `density`, and `body-color` per
  body. `Load` and `Add` clear the history.
- Keys: Ctrl or Cmd with z undoes; with Shift, or Ctrl with y, it redoes. These are handled even with nothing to
  undo, so the browser's own undo does not run. Commands `undo` and `redo` are the same operations. `State.History`
  gives `canUndo`, `canRedo` and the label of the step each acts on.
- `SaveView() ([]byte, error)` and `RestoreView([]byte) (warnings, error)`. The view file is JSON with
  `format` "decad-viewer-view", `version` 1, `camera` (`projection`, `eye`, `target`, `up`, `halfHeightMM`, `fovYDeg`),
  `display`, `background` (#rrggbb), `pickMode`, `section` (`on`, `axis`, `offset`, `flip`, optional `animate`, and optional `planes`, the further planes as
  `{axis, offset, flip, animate}`), `explode` (`factor`, `axis`; optional on restore, where a view without it
  leaves the exploded view as it is) and `bodies` (`name`,
  `visible`, `color`). Numbers are written at full precision. A restore reads at most `MaxViewBytes` (1 MiB), refuses
  unknown members, checks every value, and changes nothing unless all are valid (`ErrView`). Bodies match by name; a
  saved body with no loaded namesake is a warning. The section offset is clamped to the scene bounds.
- `Command(name, arg) (json, error)` runs `view`, `fit`, `projection`, `zoom`, `pickmode`, `clear-selection`,
  `deselect`, `fit-selection`, `display`, `background`, `body-visible`, `body-color`, `remove-body`, `isolate` and
  `show-all`, `section`, `section-axis`, `section-offset`, `section-flip`, `section-add`, `section-remove`, `section-select`, `section-animate`, `explode`, `explode-axis`, `measure`, `density`, `save-view` (returns the JSON) and `restore-view <json>` (returns `{"warnings": [...]}`); `State` and `StateJSON` give the
  page what it draws its panels from.

### `internal/spacemouse`

- `Decode(id, payload) (Report, error)` decodes the payload of an input report as WebHID delivers it, without the id
  byte: id 1 is translation and id 2 rotation (three signed 16-bit little-endian values each), id 3 a button bitmask
  (up to 8 bytes, little-endian). A short payload is `ErrShort`, another id `ErrUnknown`.
- `Lookup(vendorID, productID)`, `Products()` and `VendorIDs()` are the model table. A device not in the table still
  decodes.
- `Navigator` holds the last translation, rotation and buttons, a `Config` and a `ButtonMap`. `Apply(Report)` returns
  the buttons that went down. `Motion(dt)` returns a `Motion` for a frame: an axis is clamped to `FullScale` (350),
  inverted if asked, zeroed inside the dead zone with the rest stretched to the full range, and zeroed when its group
  is locked, or when it is not the strongest while `Dominant` is set. Pan is Tx and Tz, zoom is Ty, orbit is Rx
  (elevation) and Ry plus Rz (azimuth). Rates at full deflection and sensitivity 1 are `PanRate` (0.5 view heights per
  second), `OrbitRate` (2 rad/s) and `ZoomRate` (1 octave/s); a frame time over `MaxStep` counts as `MaxStep`.
  A report zooms or pans, never both. Once Ty is past the dead zone and no other translation is stronger (a zoom
  gesture, unless zoom is locked), Tx and Tz do not
  pan until all three translations are back inside the dead zone, so the lift of a zoom push and of the cap springing
  back leaves the view centre in place. Outside a zoom gesture, a report that pans does not zoom.
- `ButtonMap` maps a button number (0 to 63) to one of `Actions()`, each a session command: the seven views, `fit`,
  `fit-selection` and `projection toggle`. Buttons 0 and 1 start as fit and iso.
- `Navigator.MarshalSettings` and `LoadSettings` read and write the settings as JSON (`format`
  "decad-viewer-spacemouse", `version` 1). A load reads at most `MaxSettingsBytes`, refuses unknown members, ranges
  and actions, and changes nothing unless everything is valid (`ErrSettings`).
- The page owns WebHID and local storage (`web/index.html`, the SpaceMouse block). `cmd/decad-viewer` exposes
  `decadViewer.spacemouse`: `report` decodes, updates the navigator, runs button actions through `Session.Command` and
  moves the camera each animation frame through `Session.Navigate` while an axis is held. `describe` only decodes.

### `internal/meshprep`

- `Prepare(ctx, *decad.MeshBody, Options) (*Mesh, error)`; `DefaultOptions()` uses a 30 degree crease angle.
  `PrepareIdentity(ctx, *decad.MeshBody, *load.Identity, Options)` is `Prepare` with decad's faces and edges: `TriFace`
  holds decad's face index per triangle, `Faces` the face count, each non-seam edge's run of vertices becomes one
  segment per consecutive pair with `EdgeChain` the edge index, and `Chains` the edge count. An identity that does not
  fit the mesh is `load.ErrMalformed`. With a nil identity it equals `Prepare`.
- `Mesh{Origin, Min, Max r3.Vec; Positions, Normals []float32; Indices []uint32; EdgeSegments []float32; Degenerate int}`.
  `Origin` is the bounds centre in float64. `Positions` are `float32(vertex - Origin)`.
- At each source vertex the incident triangles join the first group whose normal is within the crease angle of
  theirs. Each group is one output vertex with the area-weighted normal. Without identity, edge segments are the boundary edges, the
  edges three or more triangles share, and the edges whose two faces differ by at least the crease angle.
- Without identity, faces and chains are found from the crease angle: a face is a set of triangles joined across
  smooth edges, a chain a run of feature segments that turn by less than 60 degrees.
- Zero-area triangles are dropped and counted in `Mesh.Degenerate`. A mesh over `Options.MaxTriangles`, or whose
  extent does not fit in float32, is `load.ErrLimit`.

### `internal/drawlist`

- `Build(scene.Camera, scene.Viewport, []Item) DrawList`, where `Item{Mesh *meshprep.Mesh, Sheet bool}`.
- `BuildStyled(camera, viewport, Style, overlays...)` draws with a `Style`: `Display` (a `DisplayMode`), `Background`
  and an `ItemStyle{Color, Visible}` per item. `Build` is `BuildStyled` with `DefaultStyle`. Shaded draws surfaces;
  shaded-edges adds the feature edges; wireframe draws every distinct triangle edge in the item colour with no depth
  test and no surfaces; hidden-line draws the surfaces flat in the background colour with depth, and the feature
  edges in `ContrastColor(background)`. The wire buffer of an item is built on first use. Hidden items add no calls,
  overlays included.
- `Style.Section` (`Section{Normal, D}`, the part with `dot(Normal, p) >= D` stays) and `Style.ExtraSections` clip
  every call, at most `MaxSections` planes in all: each call's `Uniforms.Clip` and `ClipMore` are the planes in the
  call's mesh coordinates, and the shaders discard fragments on the cut side of any. With a section, solids draw
  two-sided with `ColorInterior` half-strength insides and get, for each plane, calls in the surfaces pass: a stencil
  count of back faces (cull front, increment), one of front faces (cull back, decrement), and a cap quad in `CapColor`
  drawn where the stencil is not zero, then reset. The count handles cavities. A count is clipped by its own plane
  only, since whether a point of the plane is inside the solid does not depend on the other planes; the cap is clipped
  by the other planes, which cut the cross-section. With two or more planes a `StencilReset` call follows each cap: it
  draws the quad, unclipped, with no colour and no depth, and zeroes the counts the clipped cap left. A sheet is
  clipped and not capped. The cap quad is a square of the bounding sphere's diameter in the plane and is cached by
  planes and offsets.
- `Style.Offsets` displaces item i by `Offsets[i]` in world mm: the model matrix, the item's overlays and its clip
  uniform follow, buffers are shared unchanged. The section plane stays in world space. The cap quad of a displaced
  item is built for the plane in the item's own frame (`D - dot(Normal, offset)`) and cached by plane and offsets.
- `NewOutlineOverlay(segments, plane)` is a section outline: `NewSegmentOverlay` lines in `SectionOutlineColor` (the cap
  colour mixed three quarters toward white), `SectionOutlineWidthPx` wide, with a polygon offset so they show on the
  cap, clipped by every section plane except the one they lie in (either orientation). The cap stays the stencil count
  of the surfaces pass: it needs no mesh read, works at any triangle count and follows every
  plane live, while the outline comes from decad's exact cut.
- `NewSegmentOverlay(segments, colour, width, onTop)` draws world-space segments as thick lines with no item
  (`Call.Item` is -1); vertices are relative to the first point. It carries the measuring markers and dimension line.
- `NewTriangleOverlay(item, triangles, colour)` and `NewLineOverlay(item, segments, colour)` build a highlight once;
  `Build(camera, viewport, overlays...)` appends the overlays' calls as pass `overlays`, last. A triangle overlay reuses
  the item's vertex buffer, draws flat colour with `State.Overlay` (blend, depth less-or-equal, no depth write) and a
  polygon offset toward the eye. A line overlay draws each segment as a quad of `HighlightWidthPx` pixels with
  `ProgramThickLine`: per vertex the position, the other end of the segment and a side sign.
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

- Registers `globalThis.decadViewer.load(Uint8Array, name?, add?, chordMM?)` (frames or STEP; `add` appends instead of
  replacing; `chordMM` sets the wire tessellation chord and the STEP chord), a promise for `{bodies}` that rejects with
  the error text, `decadViewer.run(name, arg)` returning `{result}` or `{error}`, and `decadViewer.state()` returning
  the session state as JSON text.
- A failed load leaves the previous meshes and camera in place.
- After a frame whose hover text changed, calls `decadViewer.onhover(text)` with `HoverJSON`'s text.
- `decadViewer.screenshot()` draws a frame, reads it back in the same task and returns `{width, height, png}` with
  `png` a Uint8Array, or `{error}`.
- It converts pointer, wheel, key and pointer-leave events to session events and does nothing else with them. Pointer positions
  are relative to the canvas and scaled to framebuffer pixels.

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
- The committed corpus holds one `.dcs` and one `.step` file per fixture under `current/`, and `assembly.step`, a
  four-occurrence assembly written by `export.STEPItems` (`fixture.AssemblySTEP`, with the expected names, colours,
  placements and bounds in `fixture.AssemblyItems`). L1 decodes both formats.
- `sheet-open` is the catalogue's sheet body. It writes `DCS4`; the corpus keeps a `DCS3` sheet under `compat/`. `cone` writes `DCS2`.
- The demo and the browser tests read the committed `.dcs` files from disk. Neither imports `internal/fixture`.

## Browser build

- `GOOS=js GOARCH=wasm go build ./cmd/decad-viewer` produces the program, which needs a canvas with id `view`. `wasm_exec.js` comes from
  `$(go env GOROOT)/lib/wasm/`.
- Under build tag `e2e` the program registers `globalThis.decadViewerTest` (see `agent-docs/testing.md`, "L5
  contract"). The default build registers nothing and does not keep the drawing buffer after presenting.
- Every JS callback the program registers runs inside `Guard.Do`. A panic adds one to the panic counter, and a
  promise-returning callback rejects with the panic text.
- `go run ./cmd/decad-viewer-serve [-body file]... [-addr host:port] [-samples dir]` builds the program into a temporary
  directory and serves the page, `wasm_exec.js`, the program, each `-body` file at `/bodies/<i>` and the list of them at
  `/bodies.json` (`[{name, url}]`, empty when there are none). It also serves the sample scenes, read from the corpus
  directory `-samples` (default `internal/fixture/testdata/corpus/current`, `""` for none): body j of scene i at
  `/samples/<i>/<j>` and the list at `/samples.json` (`[{title, bodies: [{name, url}]}]`). The first scene has four
  bodies, so the exploded view has something to move apart. The command reads the corpus files from disk; it does not
  import `internal/fixture`.

## The page

`web/index.html` is plain HTML, CSS and JavaScript with no dependencies. It talks to the program only through
`globalThis.decadViewer`: `load`, `run`, `state`, `screenshot` and the `onchange` callback the program calls after a
click, a key or a command.

### Remote control

`internal/serve` creates one broker per run. The first tab to connect receives a renderer lease and
polls the broker for commands. The tab owns the session, camera and rendering. The broker keeps the
last reported state and delivers one command at a time. The lease ends when the tab closes or has
been silent for two minutes. Network listeners do not serve startup or sample files.

All controller routes use `/api/v1/`. If configured, send `Authorization: Bearer <token>`.
`serve.WithTailscale(remote.Tailscale{Users, Hosts})` (the `-tailscale-user` and `-tailscale-host` flags) lets a
request skip the token and the loopback Host check when `Tailscale.SignedIn` holds: a loopback listener, a loopback
peer, a listed `Tailscale-User-Login` and a listed Host. Its Origin must still be its own. `/remote-config.json`
reports `tokenRequired: false` to such a request.

- `POST command` takes `{"op":"camera.fit","args":{}}` or other command JSON. To load a model, send
  `application/octet-stream` with the bytes and set the `name` query parameter to a display name.
- Send an `Idempotency-Key` with the current Unix millisecond timestamp as 12 hex digits, followed
  by 20 random hex digits. Prefix it with the `generation` from `GET state` and a dot.
  The CLI generates it and accepts `-id` for retries. Repeated mutating
  commands return the same result within the 15-minute window. A changed payload for an accepted
  key returns HTTP 409. A screenshot's PNG bytes leave in its original response. Reusing the key
  returns HTTP 409, including after a lost response. A fresh key captures the frame currently shown.
- `GET state` reports the camera, total body count, a bounded body list and whether a renderer is
  connected. `GET events` sends only coalesced `state` snapshots over SSE. Read each command's
  outcome from its HTTP response. A reconnect starts with the current
  snapshot. Mutations from a previous renderer generation are refused.
- The command request returns JSON for successful changes or an `image/png` response for a capture.
  A busy renderer returns HTTP 409. A timeout can leave the outcome unknown. Use the original
  idempotency key when checking a mutation after a lost response. Upload and capture requests share
  a one-per-second limit. The renderer retries its connection with a backoff from 250 ms to 5 s.
- `POST tab/log` takes `{"tab","event","detail"}` from the page and needs no lease, so a page whose
  program has stopped can still report. The broker logs at most 60 reports a minute and refuses the
  rest with HTTP 429.

The broker logs to the logger `serve.WithLog` gives it; `decad-viewer-serve` writes text lines to
stderr. It logs renderer connections with the user agent (token replaced), disconnections with their
reason (lease released or expired) and the command they cut short, and each command when it is
admitted, delivered and finished, with its op, size, status and duration. It logs each page report
with the detail cut to 4 KiB and the token replaced. No line carries the token or the lease.

With remote control on, the page reports its start (user agent, viewport, GPU), window errors and
unhandled rejections, WebGL context loss and restore, visibility, freeze, resume and pagehide, each
remote command's receipt and end with its duration, a failure of the renderer loop, and the Go
program's exit with the last 40 lines of its output. Each report carries the wasm memory size, the
JS heap size and the visibility. Reports queue until the page knows the token, and the page replaces
the token in a report's text before it sends it. Forgetting or refusing the token stops reports until
the next connection. When the program exits, the status line asks for a reload and the renderer loop
stops.

| Command | Arguments |
|---|---|
| `scene.clear`, `camera.fit`, `screenshot.capture` | Empty object |
| `camera.preset` | `name` is front, back, left, right, top, bottom or iso |
| `camera.orbit` | `azimuth` and `elevation` in radians |

Layouts. The page has three, named in `data-layout` on `<html>`, which the page sets after it has laid itself out:

| Layout | When | Toolbar | Panel |
|---|---|---|---|
| `wide` | wider than 899 px and taller than 520 px | floats over the bottom of the canvas | a column on the right that `#btn-panel` shows or hides |
| `compact` | 899 px wide or less, portrait | a dock of six labelled buttons at the bottom | a bottom sheet with a drag handle, two snap heights and a close button |
| `rail` | 520 px tall or less, landscape | a rail of the same buttons on the right | a drawer beside the rail |

- The app bar holds the brand, Undo and Redo, and the file, export and page groups (Open, Add files, Screenshot,
  Save view, Load view, theme, help). In `compact` and `rail` those three groups are the More menu (`#btn-more`).
- The toolbar holds View (presets, fit all, fit selection, projection), Style (display mode, pick mode), Section,
  Measure (the distance tool), Explode (factor and direction) and, in `compact` and `rail`, Scene, which opens the
  panel. A group with a `.fly-toggle` and a `.fly-body` opens as a flyout above its button; View sits inline in the
  wide toolbar when the canvas is at least 760 px wide. Buttons with `data-cmd` run that command with `data-arg`;
  buttons with `data-file` open that file input.
- Display mode, pick mode, the section axis and the explode direction are segmented buttons (`.choice`) that set a
  hidden `<select>` and send its `change`; the section planes are chips that do the same for `#plane-select`.
- The panel's groups are `details.pgroup` blocks with a `data-page` of `scene` (bodies, open options), `inspect`
  (selection, readings, measure), `section` (section, planes) or `settings` (appearance, SpaceMouse). Wide, they
  stack in the column; in a sheet the tabs show one page. Turning Section or Measure on in `compact` or `rail`
  opens its page. The sheet's height is `--sheet-h`, and the canvas ends where the sheet starts, so the model stays
  in view. The panel re-reads `state()` on `onchange` and updates rows in place, so a colour picker or a slider in
  use is not rebuilt.
- The Open options group holds the chord field in mm. It is read when a file opens, applies to `.dcs` and STEP files and is
  empty for the defaults, 0.1 mm for `.dcs` and 0.01 mm for STEP. A value outside the limits is an error in the status line.
- With fewer than two bodies the Explode flyout says the view needs two or more bodies and its slider is disabled.
  In the exploded mode the canvas shows a banner with an exit button, and the controls the mode turns off are
  disabled.
- The status line shows the last result (load errors in red, a spinner while a file opens), the selected item with
  its main reading (`#sel-info`, the tap equivalent of the hover readout) and the hover readout (point in mm, then
  body and face or edge). Text from files and bodies reaches the page only as `textContent`.
- Help (`#help`) lists every tool and where it is in the current layout, the touch gestures and the keyboard
  shortcuts. The `?` key, the help button and the empty state open it; Escape closes it before it reaches the viewer,
  and Escape closes an open flyout or menu the same way. A first-run note above the toolbar points at the tools and
  is kept dismissed in local storage.
- A drop of files opens them, replacing the scene, or adds them with Shift; a `.json` file is a saved view.
- Style. Colour, spacing, radius, type, elevation, motion and layout sizes are CSS custom properties on `:root`.
  The dark theme is the default block and `[data-theme=light]` overrides the colours. An inline script in `<head>`
  sets `data-theme` before the first paint from the remembered choice (`auto`, `light` or `dark`, in local storage
  under `decad-viewer.theme`) and the system preference. The canvas background is the viewer's own and does not
  follow the theme. Icons are inline SVG symbols, the fonts are the system stack, and the page loads nothing from the
  network. Surfaces over the canvas are near-opaque, not blurred.
- Touch. Controls are at least 44 px in `compact` and `rail` and under a coarse pointer. The canvas has
  `touch-action: none`, and html and body have `overscroll-behavior: none`, so pinch and scroll go to the viewer;
  only the small exploded-view pill and the first-run note sit over the canvas. Tooltips (`data-tip`, `data-key`)
  show on hover with a fine pointer, on keyboard focus, and on a long press on a touch screen. The page honours
  `prefers-reduced-motion` by turning transitions and animations off.
- Safe areas: the app bar, dock, rail, sheet and menu pad themselves with `env(safe-area-inset-*)`.
- Loading. Until the program runs and the startup files are open, an overlay shows the download progress of
  `decad-viewer.wasm` (from its `Content-Length`) and then the files being opened. With no bodies, `#empty-state`
  shows in the viewport. The fit-selection and clear-selection buttons are disabled while nothing is selected.
- At startup the page fetches `bodies.json` and opens the listed files, and fetches `samples.json`: when it lists any
  scene, the empty state's Load sample button shows the scenes and opens the chosen one in place of the scene.
- The Measure group's density field (`#density`, g/cm³, default 1, with a list of material presets) sets the density of
  the mass readings. A value the program accepts is kept in local storage under `decad-viewer.density` and sent to the
  program again when the page starts.
- Keep model in view (`#btn-autofit`, in the page group, so in the More menu on compact screens) is on by default and is
  kept in local storage under `decad-viewer.autofit`. On, the page fits the view again two frames after the canvas
  changes size (sheet, drawer, panel, rotation) and when the explode slider is released, but only while the camera is
  where the last fit, view preset or load put it; `data-framing="pending"` on `<html>` marks the wait.
- The SpaceMouse block reads WebHID. Without it, as on phones, the block says WebHID is unavailable and why, disables
  Connect and hides the settings and diagnostics.
