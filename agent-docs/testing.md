# Test guidance

Read this file before adding, renaming or removing tests, fixtures, fuzz targets or CI test jobs, and before
adding code to any viewer layer.

## Question router

Navigation only. Sections below own the rules.

| Question | Section |
|---|---|
| Which package does a test belong in? | Layers |
| What counts as a passing check? | Oracles |
| What must layer N test? | L1 … L5 contracts |
| Where do fixtures come from? | Fixtures from the real producer |
| How do I bump decad or Go? | Committed corpus and dependency bumps |
| Fuzzing, crafted input, resource limits | Hostile input and fuzzing |
| Float tolerances | Floating point across platforms |
| Rendering without a GPU | Headless rendering in CI |
| CI jobs, budgets, sharding | CI jobs and time budgets |

## Rules

- ALWAYS assert on computed values: coordinates, counts, volumes, pixel colours. NEVER "it ran" or "no error".
- Tests use `testify/require` (never `assert`) and `t.Context()`. Prefer external `_test` packages.
- Every test class states the failure it catches in its doc comment.
- ALWAYS show a new oracle fails once: break the code it guards (or delete one bound leg) and watch it go red. State
  this in the PR description.
- NEVER pass a mesh, draw list or image to `require.Equal`. Its failure path dumps the whole value. Use the bounded
  comparison helpers in `internal/vtest`, which report counts and at most 8 differing entries.
- NEVER call `recover` in L1–L4. Fuzzing must see every panic.
- L5 ALWAYS wraps each JS callback in a `recover` that rejects the callback's promise with the panic text and
  increments a panic counter. The `e2e` hook exposes the counter, and every L5 test asserts it is 0 at the end.
  This keeps the page alive after a bug without hiding the bug from tests.
- NEVER `t.Skip` a test to get CI green. Platform-specific tests use build constraints, as listed in this file.
- Local fuzz runs and resource-limit tests ALWAYS run under `timeout` and a hard memory cap
  (e.g. `systemd-run --user --scope -p MemoryMax=4G`). `GOMEMLIMIT` is not a cap.
- A decad defect found by a viewer test → write a hand-off file in the decad checkout's `.tmp/`. NEVER open a
  GitHub issue for it.

## Layers

| Layer | Package | Owns | Builds on |
|---|---|---|---|
| L1 Input decoding | `internal/load` | format sniffing, frame header checks, frame loop, limits, calls to decad readers, tolerance choice | all GOOS |
| L2 Scene, camera, picking | `internal/scene` | body placement, camera state and matrices (float64), fit-to-bounds, picking, input-event → camera mapping | all GOOS |
| L3 Mesh preparation | `internal/meshprep` | `decad.MeshBody` → GPU-ready arrays: recentred float32 positions, normals, edge segments, indices | all GOOS |
| L4 Draw-list generation | `internal/drawlist` | scene + prepared meshes → backend-neutral draw list: buffers, pipeline state, uniforms, draw calls | all GOOS |
| L5 Presentation | `internal/present/webgl`, `cmd/decad-viewer` | executes a draw list on WebGL2, turns DOM events into L2 events, file input | `js && wasm` |
| Test support | `internal/fixture`, `internal/vtest` | real-producer fixtures, corpus, assertion helpers | all GOOS |
| Browser tests | `_e2e/` (nested module) | headless Chrome tests of L5 | linux CI job |

## Testability requirements

Later architecture designs MUST keep these. Each one exists so a property can be tested below L5.

- L1–L4 import no `syscall/js` and no cgo. The 3-OS `go test` job proves the first; the `wasm` job proves they run
  on wasm.
- L5 holds no geometry, camera or picking math. It receives a draw list and emits L2 event values only. Device
  pixel ratio conversion (CSS px → framebuffer px) is the one coordinate step L5 owns.
- The draw list is a plain Go value with exported fields. Building it twice from the same input on the same arch
  gives identical field values.
- L1 errors are classifiable with `errors.Is` into exactly these classes:
  - `load.ErrMalformed`: framing faults L1 detects itself (truncated header, declared length beyond the remaining
    input, unknown magic).
  - `load.ErrLimit`: limits L1 enforces (`load.Limits`).
  - decad's sentinels, wrapped unchanged, for faults decad detects: `decad.ErrMalformedMesh`,
    `decad.ErrMeshTooLarge`, `decad.ErrUnsupported`.
  - the context error, for cancellation.
- L1 limits are a value passed in (`load.Limits`), never package constants only.
- Production packages NEVER import `internal/fixture` or `internal/vtest`. depguard enforces this.
- L5 registers a JS test hook only under build tag `e2e` (see "L5 contract").

## Oracles

An oracle is the independent source of the expected value. Accepted oracles, strongest first:

| Oracle | Use for | Example |
|---|---|---|
| Exact arithmetic | inputs chosen so every intermediate is exact in binary64 | ortho camera, power-of-two scale, integer coordinates |
| Analytic formula | primitive geometry | box volume `20*10*5`, projected pixel of a known point |
| decad's own answer on the source body | curved geometry | `decad.Body.Volume`, `.Area`, `.Bounds`, `.DistanceToPoint`; `decad.MeshBody.Report`, `.Volume`, `.Area` |
| Differential | optimised vs brute-force paths | BVH picking vs all-triangle picking |
| Invariant | properties any valid output has | indices < vertex count, all coordinates finite |

- A decad answer used as an oracle carries its own bound (`decad.Measurement`, `decad.Box`). Use that bound. NEVER
  replace it with a literal.
- A residual check (distance from a point to the source surface) can only fail a test, never prove geometry right.
  Pair it with an exact or analytic check where one exists.
- NEVER use the code under test as its own oracle (e.g. computing expected pixel positions with `internal/scene` in
  an L2 test). Compute expected values in the test from the analytic formula.
- Mesh comparisons across a reader compare triangles as a multiset keyed by vertex coordinates, keeping each
  triangle's cyclic order. decad's STEP reader merges vertices and walks faces in its own order, so index-for-index
  equality is not expected.

## L1 contract: input decoding

The viewer loads binary frames and decad-written STEP files (see `agent-docs/design.md`, "Scope").

Lands in the same PR as `internal/load`. Inputs come from `internal/fixture` (live) and the corpus (committed).
The Input column says which reader a row exercises. Wire input (`.dcs`) is tessellated at a tolerance L1 chooses.
STEP input goes through `bodywire.ReadSTEPAssembly` and `TessellateTopology`, which cuts circular edges at
`Limits.STEPChord`, or at 0.01 mm when zero. A file without assembly structure gives one received body.

| Test class | Input | Oracle | Catches |
|---|---|---|---|
| Sniffing | both | `DCS1`/`DCS2`/`DCS3`/`DCS4` magic, STEP `ISO-10303-21;` header, other bytes → `load.ErrMalformed` | wrong reader chosen; unknown input reaching a decad reader |
| Planar round trip (`box`) | both | bounds exact (`require.Equal`); analytic volume within `MeshBody.Volume`'s bound | lost or moved vertices; unit mix-up (m vs mm) |
| Curved round trip, wire (`plate-hole`, `cylinder-rotated`) at `tol` and `tol/4` | wire | source `Body.Volume` ± its bound ± `Body.Area × tol`; every triangle centroid's `Body.DistanceToPoint` ≤ `tol` + bound | tessellation coarser than requested; rotated-axis decoding errors |
| Finer tolerance refines | wire | triangle count at `tol/4` > at `tol`; volume error at `tol/4` ≤ at `tol` | tolerance not passed through; mesh cached across tolerance changes |
| Curved round trip, STEP (`plate-hole`, `cylinder-rotated`) | STEP | source `Body.Volume` ± its bound ± `Body.Area × 0.01 mm` | STEP path dropping or misplacing curved faces |
| Multi-shell (`cavity`) | both | source volume ± bound ± area term; `MeshBody.Report` shows 2 shells | inner void dropped |
| Analytic body sent faceted (`cone`) | wire | magic `DCS2`; `SourceBoundaryBound` returns true; L1 requests max(own tolerance, bound); volume within source `Body.Volume` ± its bound ± `Body.Area × bound` | viewer requesting below the bound and refusing valid files |
| Held facets (`faceted`) | wire | magic `DCS2`; triangle multiset equals that of source `Body.Tessellate` at the sender's verification tolerance | held facets altered or re-sampled |
| Bound not shown as proven | wire | the body's L1 metadata marks the bound as the sender's claim | UI presenting an unverified claim as proof |
| Sheet frame (`sheet-open`) | wire | magic `DCS4`; `IsSheet` true; triangle multiset equals source `Body.Tessellate(ctx, verificationTol, decad.WithVerification(decad.VerifyBoundary))`; `Report.BoundaryEdges` equal | winding flipped; sheet treated as solid |
| Sheet frame, legacy (`compat/.../sheet-open.dcs`) | wire | the committed `DCS3` frame decodes with magic `DCS3`, the sheet flag and boundary edges | a receiver that refuses `DCS3` once `DCS4` is accepted |
| Identity counts (`rounded-box`) | both | ten faces (six planes, four cylinders) and 24 edges; every triangle names a face; every edge lists mesh vertices | identity lost between decad and the body |
| Identity mesh | wire | the body's triangle multiset equals `bodywire.Body.Tessellate` at the same chord | identity changing the mesh |
| Identity sheet and fallback | wire, STEP | the `DCS4` sheet has two faceted faces of 100 and 50 mm²; the legacy `DCS3` frame has none | groups merged; identity invented |
| Assembly identity | STEP | all four occurrences have identity; both boxes have six faces and twelve edges, exact face areas and placed edge chains | identity lost or assigned to the wrong placement |
| Sheet STEP (`sheet-open`) | STEP | `Report.BoundaryEdges` > 0; mesh not closed; `MeshBody.Area` within source `Body.Area` ± its bound ± 0.01 mm × boundary length | open shells refused or closed |
| Multi-frame file | wire | 3 concatenated frames → 3 bodies in order; truncated 3rd frame → `load.ErrMalformed`, no bodies | frames after the first ignored; partial scene on error |
| STEP assembly: placements (`assembly.step`) | STEP | four bodies in file order named `base-plate`, `block-left`, `block-right`, `cone-standing`; each body's bounds equal the hand-computed box of its part under its placement (exact for planar parts; the cone inside by up to `fixture.STEPToleranceMM`, outside by rounding); every placed mesh is closed, and the cone's volume equals the unplaced cone's | placement dropped, applied twice or to the wrong part; reflection or scale |
| STEP assembly: colours and sharing | STEP | plate `200,60,60`, both blocks `60,160,80`, cone nil; the blocks are distinct meshes of equal size at different places | colour lost or misassigned; occurrences sharing one placed mesh |
| STEP assembly: plain file | STEP | one body, no name, no colour, vertices and triangles identical to `decad.ReadSTEP` | the assembly reader changing single-body files |
| STEP assembly: limits | STEP | `MaxBodies` 3 → `ErrLimit`; `MaxDecodedBytes` 4096 → `ErrLimit`; `MaxTriangles` 8 → `decad.ErrMeshTooLarge`; no bodies each time | limits skipped for assemblies |
| Corpus decode | both | every corpus file decodes; decoded mesh bounds may sit inside the manifest (source) bounds by up to `fixture.STEPToleranceMM` (0.1 mm, the STEP writer tolerance for faceted bodies) and never outside them by more than the reader chord plus rounding; `IsSheet` matches manifest | decad bump breaking files written by older decad |
| Chord limits | wire, STEP | `MinChordMM` and `MaxChordMM` decode at exactly that chord; below, above, NaN and Inf are `load.ErrLimit`, for `ChordMM` and for a non-zero `STEPChord` (negative too); `STEPChord` zero reports `STEPChordMM`, and `ChordMM` never changes a STEP body | silent clamping; the wire chord leaking into STEP |
| STEP chord | STEP | `plate-hole` at chords 10, 2, 0.5, 0.05, 0.01 and 0.0005 has `4n+16` triangles, n = max(ceil(2 pi / (2 acos(1 - chord/5))), 3), and reports that chord; the assembly's plate has the same count; volume within both bounds and area × chord | chord not reaching received-body tessellation; assembly parts read at another chord |
| Cancellation | both | already-cancelled context derived from `t.Context()` → context error, decad never called | work continuing after the user cancels |
| Hostile regression set | both | see "Hostile input and fuzzing" | panics, unbounded allocation |

## L2 contract: scene, camera, picking

Lands with `internal/scene`. Use exact arithmetic wherever the scene allows it (see "Floating point across
platforms").

Picking lives in `internal/pick`, which imports `scene`; its tests are the pick rows below. `Camera.Ray` is the unproject. The ortho zoom row's
expected values are worked by hand from the formula, so the test does not use the code under test as its oracle.

| Test class | Oracle | Catches |
|---|---|---|
| Exact ortho projection | camera looking down −Z, power-of-two half-height, integer points → exact pixel coordinates | matrix layout, sign and handedness errors |
| Perspective axis point | point on the view axis projects to the viewport centre exactly | off-centre projection |
| Project/unproject round trip | `vtest.Bound` from input magnitude and op count | inverse not matching forward |
| Fit to bounds | all 8 bbox corners project inside the viewport; projected extent ≥ half the shorter viewport side | model clipped, or framed too small |
| Orbit invariants | after 1000 orbit steps: eye–target distance and basis orthonormality within `vtest.Bound` | accumulated drift (slow zoom, skewed basis) |
| Elevation pole | orbit through ±90° keeps a finite, orthonormal basis | gimbal flip, NaN |
| Zoom to cursor | ortho, dyadic inputs: world point under the cursor is unchanged, exact | zoom drifting off the cursor |
| Depth precision | after fit to `box` scaled ×100, two points 0.01 mm apart along the view axis at the far bbox face map to distinct float32 NDC depths | near plane too small → z-fighting |
| Event mapping | drag `(dx,dy)` → orbit angles at the stated sensitivity; wheel → zoom factor | wrong axis or sign on input |
| Analytic pick | ortho view of `box`; ray through pixel centre `(i+0.5, j+0.5)` hits the top face at an exact point | half-pixel offset; wrong ray origin |
| Nearest hit | two boxes overlapping in view → nearer body | first or farthest hit returned |
| Miss | ray outside all bounds → no hit | false positives |
| Pick in placed body | hit point's `Body.DistanceToPoint` on the source body ≤ tessellation tolerance + bound | placement transform not applied |
| Differential pick | accelerated vs brute force over 256 rays per fixture: same body, triangle and bit-equal hit parameter | acceleration structure bugs |
| Clip set | a point is kept when every plane keeps it; the empty set keeps all; the ray over a box cut by two planes meets the inside of the bottom, and over the cut half misses; BVH and brute force agree over 256 rays | a ray stopping at the first plane |
| Clipped pick | a ray over the box with z <= 2.5 kept skips the clipped top and hits the bottom from behind (T = 64, back flag); BVH and brute force agree over 256 clipped rays per fixture | clipped surfaces picked; BVH disagreeing under a clip |
| Vertex snap | front view: a click 3 px from the corner (0, 0, 0) picks exactly it, the coincident back corner loses on depth, 20 px away picks nothing, a corner behind the surface depth or cut away is refused | snapping to hidden or wrong corners |
| Tie-break | dyadic ray through a shared edge → lower triangle index | nondeterministic picks |
| Edge pick | front view: pixel one row off the bottom front edge picks the front, not the coincident back, segment; a pixel beyond the tolerance picks nothing; the edge behind the body is hidden once the surface depth is given | wrong segment, tolerance ignored, edges picked through material |
| Determinism | same scene twice → identical matrices | hidden state, map order |
| Zoom to cursor, perspective | after a zoom, the target-plane point under the cursor (by `Camera.Ray`) is unchanged within `vtest.Bound`, at the size limits too | zoom drifting off the cursor |
| View presets | bounds with an exactly representable diagonal: eye offset and screen-right vector of each preset equal the hand-worked values | wrong axis, sign or handedness |
| Fit, fit bounds, projection switch | direction kept; corners inside the viewport; the target plane keeps its screen size across a projection switch | model clipped after zoom; jump on switch |
| Ray | top-down ortho: the ray through a pixel centre starts at the analytic point; ray points projected with `ToPixel` land on their pixel | half-pixel offset; unproject not inverting the projection |
| Explode offsets | dyadic centres: radial and axis offsets equal the hand-worked products; zero, clamped, non-finite, zero-axis and non-unit-axis inputs; offsets about the mean centre sum to zero | wrong direction, scale or clamp |
| Offset pick | the box displaced by 24 mm is hit at its new place at the exact world point and not at the old; BVH and brute force agree; edge and vertex snaps report displaced points; the original index is unchanged | picking where the body was |
| `FuzzCameraEvents`, `FuzzPick` | see "Hostile input and fuzzing" | NaN propagation, panics |

## Output contract

| Test class | Oracle | Catches |
|---|---|---|
| PNG round trip | a 3 x 2 image of six distinct pixels decodes to the same pixels at the same positions | flipped, shifted or colour-swapped export |
| PNG sizes | zero, negative, overflowing and mismatched sizes are `ErrSize` before any allocation | an encoder that trusts its dimensions |
| Save and restore | a configured session saved and restored into a fresh one gives the bit-identical camera and equal modes, section and body appearance; a second save is the same JSON | state lost or rounded |
| Hand-written view | a view written by hand sets exactly what it names; an unknown body is a warning | dependence on this program's writer |
| Hostile view | 21 broken or hostile texts (not JSON, wrong format or version, no view direction, overflow, unknown members, bad colours, wrong types, over the size limit) are `ErrView` and change nothing | a half-applied or crashing restore |
| `FuzzRestoreView` | see "Hostile input and fuzzing" | panics or an unusable camera from crafted views |

## Measure contract

Lands with `internal/measure`. Oracles are analytic first, then decad's own answer on the source body.

| Test class | Oracle | Catches |
|---|---|---|
| Box properties | area 700 and volume 1000 within decad's bound, exact bounds; `MassProperties` centre (10, 5, 2.5), inertia V rho/12 (b² + c²) per axis in g·mm², mass at 1 and 7.85 g/cm³, each within decad's bound | formula or unit errors |
| Cylinder properties | rotated Ø12 × 30 cylinder at 0.03 mm chord (decad cannot prove coarser meshes): centre at the rotated (0, 0, 15); tensor I_perp E + (I_ax - I_perp) d dᵀ within 4 chord / r | placement and sign errors in the tensor |
| Mass against decad | plate with hole and rotated cylinder: `Body.MassProperties` of the source at 1 g/cm³ against `MeshBody.MassProperties` of the tessellation: mass within both bounds plus 4 chord / r, centre within chord, diagonal inertia likewise | errors the analytic bodies miss |
| Section cuts | box at z = 2.5, x = 4, y = 7: area 200, 50, 100 and perimeter 60, 30, 50 exactly, bound 0, one region; the outline's points lie on the rectangle and its shoelace area and length equal decad's; cavity cube: 300 and 120 with one hole; plate with hole: 1200 minus the hole's area and 140 plus its perimeter between the inscribed polygon and the circle (4 chord / r), every point on the plate edge or within the chord of the hole circle; rotated cylinder cut through its middle: pi r² / cos(theta) and the integrated ellipse perimeter, less 4 chord / r, every point within the chord of the axis distance r; a sheet, a bad axis, a non-finite offset and a cancelled context are errors | wrong plane, unit or handedness; holes added; tilt ignored |
| Received readings (`rounded-box`) | face areas 20, 20, 34 + 4 pi (twice), 120 (twice) and 20 pi (four times) mm², their sum the body area; edge lengths 20, 6, 1 and pi; the bore of `plate-hole` reads 40 pi at chords 2 and 0.05 | a reading that follows the chord or the tessellation |
| Face areas | per fixture, the face areas sum to decad's `MeshBody.Area` within its bound and the float32 storage allowance; box faces 200, 100, 50; the cylinder wall under 2 pi r h by at most 2 pi h chord | faces dropped or counted twice |
| Chain lengths | box edges 20, 10, 5 exactly; the plate's two rims under 2 pi r by at most 2 pi chord | wrong segments or units |
| Distance | (1, 2, -3) to (4, 6, 9): delta (3, 4, 12), length 13 | sign and axis errors |
| Body clearance | 2 mm cube against cubes by hand: 3 mm clear along X reads 3 with witnesses (2, 0, 0) and (5, 0, 0); diagonal 3 sqrt 2 with (2, 2, 0) and (5, 5, 0); overlapping, equal and nested read 0 with one point | wrong distance, witness or zero case |
| Clearance off surface | the unit tetrahedron against itself moved by (1, 1, 1): 2 / sqrt 3, the first witness (1/3, 1/3, 1/3) within `OffSurface`, which is positive, the second exactly (1, 1, 1) | a rounded witness shown as exact |
| Clearance refusals | an open sheet is `decad.ErrNotSolid`; a cancelled context is its error | clearance of what is not a solid |
| Open sheet | no volume, no mass; area 150 | volume reported for a sheet |
| Far from origin | the 2 mm cube at 2^20 mm keeps volume, centre and inertia | precision lost away from the origin |

## Session contract: gestures and commands

Lands with `internal/session`. Tests drive the session with event values, use fixture bodies and power-of-two
cameras, and compute expected cameras by hand.

| Test class | Oracle | Catches |
|---|---|---|
| Load | the camera targets the box centre exactly; a cancelled load leaves the camera and bodies unchanged | failed load disturbing the scene |
| Mouse orbit and pan | azimuth changes by `-dx / 256` rad within `vtest.Bound`; a 16 px shift, middle or right drag moves the ortho target by exactly 2 mm | wrong axis, sign or scale |
| Touch pinch | after both fingers move apart along their line, each finger still holds its starting world point and the half height is halved | content slipping under the fingers |
| Wheel | mouse wheel in pixels, lines and ctrl-pinch give the exact zoom-to-cursor result; trackpad scroll pans by the delta times `PixelScale` | wheel kinds mixed up; wrong pan direction |
| Keys | each shortcut gives its preset direction, fit, projection toggle, arrow step; ctrl, alt and meta chords return false | wrong binding; swallowed browser shortcuts |
| Commands | each command equals its shortcut; unknown commands are `session.ErrCommand` and change nothing; `StateJSON` is exact | table disagreeing with shortcuts |
| Click selection | in the default view, clicks on the front, right and top face centres select the face whose triangles lie in y = 0, x = 20 and z = 5; the click one pixel off an edge selects its chain; ctrl toggles; a click on nothing clears; Escape clears | wrong face or kind; stale selection |
| Click versus drag | a drag, and the last finger of a pinch, select nothing; a tap does | gestures selecting |
| Hover | the hover is the face under the cursor after the next frame, and clears on leave; the selection stays empty | hover selecting; hover never clearing |
| Highlight overlays | selected face → one overlay call over its 2 triangles; hover adds one; hovering the selected face adds none; an edge → one thick-line call of 6 vertices per segment | highlights missing or doubled |
| Hover readout | top view, pixel (192, 48) reads the point (8, 2, 5) exactly and the top face; body mode reads the body name, edge mode keeps the point and names nothing; off the box, off the canvas or a pressed button reads nothing; after the zoom key the same pixel reads a new point on z = 5 that projects back to it | readout of the wrong point or item; a stale reading after the view moved |
| History stack | a registered counter part: three edits undo in reverse and redo forward; an edit after an undo drops the redo steps; an edit that changes nothing records nothing; empty stacks report false | wrong order; leaking redo; phantom steps |
| History registration | empty name, nil part and repeated name are `ErrTrack`; a part registered after a step is left alone by it | unsafe registration; undo touching state a step never saw |
| History grouping and depth | edits with one key inside the window are one step that undoes to before the first; another key or time past the window starts a new step; an edit and its reverse leave no step; `MaxHistory` + 5 edits keep `MaxHistory` | a slider drag making a hundred steps; separate edits merging; unbounded memory |
| Undo of scene state | box and plate: remove-body undoes to the same meshes, colours, visibility and selection, and the frame draws them; display, background, section planes, explode, distance points undo to the exact earlier `State` and redo to the later; an orbit is not a step and is not undone; Load and Add clear the stacks | state lost or stale after undo; camera moved by undo |
| History keys and commands | Ctrl-Z and Cmd-Z undo, Ctrl-Shift-Z, Cmd-Shift-Z and Ctrl-Y redo, handled with empty stacks; d, c, m are steps; Alt chords and Ctrl-F stay unhandled; the commands equal the methods | shortcuts not reaching the stack; swallowed browser chords |
| Fit selection | key `z` centres on the selected face's bounds centre; nothing selected fits the scene | fit ignoring the selection |
| Add, remove | add keeps the first body, names and palette colours, unions the bounds exactly and keeps the selection; a failed add changes nothing; remove renumbers or drops selection items | replace instead of append; stale selection indices |
| Visibility | over the overlap a click meets the nearer box, and the plate once the box is hidden; no call draws a hidden body; isolate and show-all restore | hidden bodies drawn or picked |
| Section | commands set axis, offset (clamped), flip and on; the frame has 3 stencil calls only while on; the clip uniform flips sign with the flip; a click on the cap selects nothing, flipped it selects the kept top face | wrong plane; stale state; clicks through the cap |
| Exploded mode | the mode follows the factor and the key e leaves it; with points measured assembled, the mode hides the readout and markers, keeps the points, refuses measure commands, ignores d and Escape's clearing, selects on click and takes no point, and leaving brings back the same points, tool, readout (distance 4) and markers; with two swept planes the mode has no stencil calls, refuses every section command, ignores c, does not animate, picks uncut, and leaving restores the planes, 16 stencil calls and the sweep; a body's bounds and centre rows go and its size, area, volume, mass and inertia stay; a view saved in the mode restores into it | tools cleared or live in the mode; state lost across it |
| Section readings | box cut by z = 2.5 then also x = 4 reads 200 mm² and 60 mm, then 50 mm² and 30 mm, per plane, unchanged by flip; the plate over 150 offsets (past the cache size) returns the first offsets' readings; a hidden body, a sheet and the exploded mode have none and leaving the mode restores them; a sphere over `SyncTriangles` is `pending` with no outline until `SettleSection`, a cancelled settle reads nothing, and the settled area is under the circle's and over 99 % of it | cache serving another offset; readings of hidden or sheet bodies; a large body cut inside a frame |
| Section outline | the box at z = 2.5 has one outline call in the outline colour, unclipped by its own plane; with a second plane at x = 4 each outline is clipped by the other plane only | outline clipped by its own plane or by none |
| Section planes | add, select, remove and animate commands manage up to six planes and refuse the seventh, the last plane's removal and bad indexes; the section commands change the current plane only; stencil calls are 3, 8 and 12 for one, two and three planes; picking follows every plane and a cap click selects nothing; saved views keep all planes, animation included, and refuse too many planes, unknown axes and unknown members | one plane honoured; plane list lost or corrupted |
| Section animation | with dyadic bounds the offset after each 1 s step is exact (1.25, 2.5, 3.75, 5, then back down); zero, negative and over-long steps; off section and off plane stand still; a manual offset moves the sweep | drift, jumps or a frozen plane |
| Distance tool | pixels (192, 48) and (216, 16) of the top view pick (8, 2, 5) and (11, 6, 5): distance exactly 5, dx 3, dy 4, dz 0, bound 2 × 0.1 mm; a third click restarts; Escape clears; the selection is untouched; a click 3 px from a corner snaps to it exactly, 20 px does not; a click on nothing takes no point | wrong points; snapping errors; tool leaking into selection |
| Clearance readout | two cubes selected as bodies (or two distance points on them) read decad's 3 mm with witnesses (2, 0, 0) and (5, 0, 0) and one overlay call of 42 vertices in the clearance colour; one body or two points on one body give none; hiding a body removes it; the exploded view keeps the readout and draws no segment; the assembly's blocks read 10 mm with (20, 10, 4) and (20, 20, 4) | clearance of the wrong pair; a segment at the assembled place of an exploded scene |
| Measure overlay | one point: 3 marker segments; two: 7 segments, no item, no depth test, 3 px wide | dimension line not drawn |
| Fillet face and edge readings | from above, the fillet pixel selects one cylinder face labelled `(cylinder)` of 20 pi mm² from decad; the tangent line selects an edge of exactly 20 mm; the end arc reads pi | a face or edge from the crease angle; mesh readings of curved geometry |
| Mass rows | the box as a body at 1 and 7.85 g/cm³: mass rho, centre (10, 5, 2.5) and the cuboid inertia, all source `decad` with bounds, in g·mm²; the rotated cylinder at the default chord shows the mass of decad's volume and a `centre and inertia unavailable` row, no centre or inertia | moments from anywhere but decad; a refusal shown as invented numbers |
| Selection readouts | top face 200 mm² and a bottom edge 20 mm, both decad's readings; body volume 1000 and area 700 from decad, bounds, mass 1 g and 7.85 g at 7.85 g/cm³, centre (10, 5, 2.5); a sheet has no volume, mass or centre; bad density or tool arguments are refused | wrong readings or sources |
| Colour, background, display | commands set the uniforms and clear colour exactly; bad colours and modes are refused; key `m` visits the four modes in order | appearance not reaching the draw list |
| Exploded view | commands set factor and axis (clamped, bad text refused, unchanged); bounds equal the displaced union exactly; mesh arrays hash equal before, during and after; a click selects the displaced body at the displaced point and nothing at the old place; fit selection frames the displaced centre; a section is unavailable in the mode (see "Exploded mode"); save and restore keep factor and axis and refuse bad members; adding and removing bodies refresh the offsets | offsets lost or stale in picking, sections, measuring or saved views; mesh data touched |
| `FuzzSessionInput` | see "Hostile input and fuzzing" | NaN, gimbal flip, division by zero in gestures |

## L3 contract: mesh preparation

Lands with `internal/meshprep`. Inputs are `decad.MeshBody` values from the fixtures or from `decad.NewMeshBody`
on generated arrays (allowed here because decad's constructor is the real producer of L3's input type).

| Test class | Oracle | Catches |
|---|---|---|
| Triangle preservation | multiset of source triangles (mapped back through any vertex split), cyclic order kept | dropped, duplicated or flipped triangles |
| Recentre precision | each `float32 position + origin` within half a float32 ulp of the source vertex at the largest local coordinate (`math.Nextafter32`) | jitter on bodies far from origin |
| Far-offset body | `box` translated by 2^20 mm | precision loss after recentring |
| Flat normals | float64 cross product of the source triangle, normalised, then float32 | wrong normal formula |
| Outward normals | closed fixture: signed volume Σ(area × (n · centroid))/3 from the prepared normals and source vertices is positive and within `vtest.Bound` of source `MeshBody.Volume` | normals flipped for solids |
| Crease split | cylinder wall vertices smooth; cap–wall edge split; fixture dihedral angles ≥ 10° away from the threshold | faceted curved walls; smoothed hard edges |
| Feature edges | `box` → 12 edges; sheet boundary segments = source `Report.BoundaryEdges` | missing or extra outline lines |
| Index width (only if L3 picks uint16; `meshprep` uses uint32) | generated mesh with 65 535 and 65 536 vertices | index wrap-around |
| Limit | over-limit triangle count, or coordinates that overflow float32 relative to the centre → `load.ErrLimit` before allocating | out-of-memory on huge meshes; infinite coordinates on the GPU |
| Degenerate | zero-area triangles are dropped and counted; no NaN normal | NaN normals from degenerate input |
| Faces and chains | analytic counts per fixture: box 6 faces and 12 chains; plate with hole 7 and 14; cylinder 3 and 2; cavity 12 and 24; open two-wall sheet 2 and 7; ids dense; every triangle of a box face has the same normal | faces merged across sharp edges; chains split along smooth ones |
| Identity faces and edges (`rounded-box`) | ten faces and 24 edges where the crease angle finds fewer faces; the 24 polylines are eight of 20 mm, four of 6, four of 1 and eight under pi by at most (pi/2) chord | tangent fillets merged; arcs split or missed |
| Identity face geometry | triangles of a plane lie in a coordinate plane; triangles of a fillet are 2 mm from one of four hand-placed axes | triangles given to the wrong face |
| Identity mismatch | a short triangle map, a face past the count and a vertex past the mesh are `load.ErrMalformed` | an identity trusted without a check |
| Determinism | twice → equal `vtest.Hash` | map iteration order changing edges per run |
| `FuzzMeshPrep` | see "Hostile input and fuzzing" | panics on odd meshes |

## L4 contract: draw-list generation

Lands with `internal/drawlist`.

| Test class | Oracle | Catches |
|---|---|---|
| Coverage | each prepared mesh drawn exactly once per pass; index ranges inside their buffers | missing bodies; out-of-range GPU reads |
| Alignment | every buffer byte offset is a multiple of its element size | WebGL `INVALID_OPERATION` at draw time |
| Pipeline state by body kind | solids: back-face cull on; sheets: cull off and two-sided shading flag set | sheets with missing back sides |
| Pass order | surfaces with polygon offset, then edges with depth test on, then overlays | edges hidden by z-fighting or drawn through bodies |
| Matrix upload | uniform equals the L2 camera × placement matrix converted to float32 in column-major order; translation at elements 12–14 | transposed matrices |
| Overlays | a triangle overlay holds exactly the named triangles' indices over the item's vertex buffer, in blend state with a polygon offset toward the eye; a line overlay has 6 vertices of 7 floats per segment with the hand-worked side signs; empty or out-of-range lists give nil; two builds share the overlay's buffers by address | highlights over wrong triangles; thick-line quads inside out; re-upload every frame |
| Multi-section | the box under z <= 1.5 and x <= 10 has nine surface calls: the surface with both clip planes, then per plane two counts clipped by that plane alone, a cap clipped by the other plane alone, and an unclipped reset sharing the cap's quad; edges carry both planes; each quad lies exactly in its plane and is shared by address on a second build; a seventh plane is ignored; a plane that misses the box adds no calls but still clips the other cap | count or cap clipped by the wrong planes; missing reset; planes beyond the shader limit |
| Section | plane keeping z <= 1.5: every clipped call has the hand-worked clip uniform (0, 0, -1, 1), a solid gets count-back, count-front and cap calls with the stated cull, stencil and depth state, a sheet only its clipped call; the cap quad lies exactly in the plane and covers the footprint; off, hidden, wireframe or a plane that misses the box give no stencil call; the quad is cached by plane | wrong side or amount clipped; missing or wrong cap calls; sheets capped |
| Offset | the box displaced by (6, 0, 2) has the hand-worked MVP translation in both passes and in an overlay and shares its buffers by address; a plane under the displaced box gives no cap calls and the hand-worked clip uniform; the cap quad placed by the displaced matrix lies in the world plane and covers the displaced footprint; other offsets give a new quad | offset ignored; section plane following the body; stale cap |
| Display modes | shaded: surfaces only; shaded-edges adds edges; wireframe: no surfaces, one depth-test-free line call in the body colour; hidden-line: flat background-coloured surfaces with depth and contrast-coloured edges, dark lines on a light background | modes drawing the wrong passes or states |
| Wire buffer | box: 6 faces × (4 border edges + 1 diagonal) = 30 edges, 60 vertices, every segment a triangle edge; built once and shared by address | missing or doubled edges; rebuilt each frame |
| Style | hidden items have no call in any pass, overlays included; colours go to the item named; the background is the clear colour; items past the style use the default | hidden bodies drawn; colours on the wrong body |
| Determinism | twice → equal `vtest.Hash` | flicker from unstable ordering |

## L5 contract: presentation

Lands with `internal/present/webgl`. Tests live in `_e2e/` and run in the `browser` job only. With build tag
`e2e`, the wasm binary registers `globalThis.decadViewerTest`:

| Member | Shape |
|---|---|
| `load(bytes)` | `Uint8Array` → `Promise<{bodies: number}>`; rejects with the error text |
| `setView(json)` | `{"projection":"ortho"\|"persp","eye":[x,y,z],"target":[x,y,z],"up":[x,y,z],"halfHeightMM":n,"fovYDeg":n}` |
| `render()` | draws one frame synchronously |
| `pixels()` | `{width, height, rgba: Uint8Array}`, rows top-down (the hook flips `readPixels` output) |
| `lastPick()` | `{body, triangle, kind, index, point}` for the triangle the last click met and what it selected, or `null` when it met nothing |
| `panics()` | number of panics recovered since load |
| `getView()` | the camera as JSON text, in the shape `setView` takes |
| `rendererInfo()` | `UNMASKED_RENDERER_WEBGL` string |
| `crash()` | `Promise` whose callback panics: rejects with the panic text and raises `panics()` by 1 |

Probe rules: probe pixels sit ≥ 3 px from every projected edge. Colour tolerance is ±2 per 8-bit channel (1 for
rounding between Go and the GPU, 1 for float32 shader arithmetic). Expected colours come from the shading formula
evaluated in the test.

| Test class | Oracle | Catches |
|---|---|---|
| Renderer check | `rendererInfo()` contains `SwiftShader` | job silently running a different renderer |
| Background | probe outside projected bounds = clear colour, exact | viewport or clear misconfigured |
| Asymmetric placement | `box` offset to +X, +Y in ortho front view → top-right probe is body colour, bottom-left is background | transposed or mirrored matrices; `readPixels` Y flip |
| Face shading | probe at a face centre = Lambert colour for its analytic normal | normals not uploaded; shader errors |
| Depth order | two overlapping boxes → overlap probe = nearer box's colour | depth test off or inverted |
| Sheet back side | sheet seen from behind → back material colour | culling on sheets |
| Edge overlay | some pixel in the 3×3 window on a projected box edge = edge colour | edge pass missing or hidden |
| Guard recovers | `crash()` rejects with `panic: ` text; `panics()` = 1; the next `render()` is unchanged | a panic ending the page or going uncounted |
| HiDPI framebuffer | `deviceScaleFactor` 2: frame is twice the CSS size; probes land on doubled positions | CSS px vs framebuffer px errors |
| Pointer through DOM | CDP mouse drag, wheel at device scale 1 and 2, touch pinch and key presses → `getView()` equals the hand-worked camera; key 5 renders the top face colour at the centre | events lost between DOM and session; CSS px vs framebuffer px |
| Pick through DOM | CDP mouse click at a CSS point at device scale 1 and 2 → `lastPick()` has the hit point on the clicked face within one pixel, and the face pixel carries the selection tint while another face keeps its shading | CSS px vs framebuffer px errors; highlight not drawn |
| Display modes | `display` command: shaded has no edge line pixel, shaded-edges has; wireframe shows no surface off the diagonals and a body-coloured line on the edge; hidden-line shows the clear colour on the surface and the contrast line; a body behind the box is drawn in wireframe only | modes not reaching the GPU |
| Explode | box and plate exploded radially by 1: the moved box top shows where the scene was clear, the plate shows where the box was, and factor 0 restores the clear pixel | offset not reaching the GPU |
| Exploded mode section | with a cut at z = 2.5 the plate shows the cap colour; exploded, box and plate show uncut and section commands are refused; leaving brings the cap back | a section cutting the exploded scene, or lost by it |
| Multi-section cap | four oblique views of a box and a cavity cube, probes at analytic projections: the cap of each plane is the flat cap colour where it is and the clear colour where another plane cuts it (z <= 2.5 with x <= 10; the slab x >= 5 with x <= 15 from both sides, where the ray leaves the kept part inside the solid; three planes at a corner); the ray through a cut z cap that meets the empty x plane stays the clear colour; the cavity wall is cap and the void floor shaded under two planes | cap not clipped by the other plane; count over the whole kept ray; stencil left from one plane to the next |
| Section outline | top view of the box cut at z = 2.5: a pixel within one of the footprint's front edge is the outline colour, six pixels inside is the cap colour, six outside the clear colour | outline missing, offset or under the cap |
| Section cap | top view of the box cut at z = 2.5: footprint probes are the flat cap colour, probes just outside are the clear colour, uncut and flipped show the top face; the cavity cut shows cap on the wall and the floor in the void | cap missing or misplaced; stencil count ignoring the inner shell |
| Distance measure | top view: clicks on two pixels read distance 5, dx 3, dy 4 in the page state with bound 0.2, and the dimension line pixel at the midpoint is the measure colour over the box | measurements lost in the bridge |
| Face and edge identity | top view of `rounded-box`: the fillet pixel selects a `(cylinder)` face of 20 pi from decad, the tangent line an edge of 20 mm, the end arc a length of pi | identity lost in the bridge |
| Density | 7.85 typed in the field gives the box 7.85 g, is kept in local storage, is applied after a reload, and 0 is not kept | density not reaching the readings or forgotten |
| Body clearance | the assembly's blocks measured by two distance clicks read decad's 10 mm with the points (20, 10, 4) and (20, 20, 4), and the closest-point segment is drawn in its colour at (20, 15) | clearance lost in the bridge |
| Selection readouts | a click selects the top face with area 200 from decad; body mode reads volume 1000 and area 700 from decad | readings not reaching the page |
| Screenshot | at device scale 2 the PNG is 512 px square, the front-face pixel has the face colour, the background corners the clear colour, and four probes equal the framebuffer read-back | empty, flipped or mis-sized export |
| Save and restore through the page | after orbit, section and recolour the saved text restored into a fresh page gives the same camera and the same frame; a refused restore changes nothing | view state lost in the bridge |
| Body appearance | colour, hide and background commands change the probed pixels: red box top, the plate's palette colour behind the hidden box, a white corner | per-body state lost in the bridge |
| Hover and edge highlight | cursor over a face → hover tint at that pixel, cursor off the canvas → the plain frame again; a selected edge draws the opaque selection colour on the background one pixel beside it | hover never drawn or never cleared; thick line not drawn |
| Load failure | corrupt bytes → `load` rejects with L1's error text; a following `render()` still shows the previous scene; `panics()` = 0 | L1 errors lost in the JS bridge; a failed load clearing or corrupting the scene |

## SpaceMouse contract

Lands with `internal/spacemouse` and the page's SpaceMouse block. Reports are written by hand, byte by byte; there is
no device in CI.

| Test class | Oracle | Catches |
|---|---|---|
| Axes | hand-written bytes: `01 00 ff ff 5e 01` is (1, -1, 350); `00 80 ff 7f 00 01` is (-32768, 32767, 256) | byte order, sign, axis order |
| Buttons | `05 80` is bits 0, 2 and 15; bytes past the eighth are ignored | bit order or width |
| Refusals | 5-byte axis report, empty button report: `ErrShort`; id 9: `ErrUnknown` | short or unknown reports read as zeros |
| Motion axes | full deflection of each axis for 1/16 s gives the hand-worked pan, zoom and orbit of the documented rates, in the documented direction; beyond full scale is full scale; tilt and twist add and cap | wrong axis, sign or rate |
| Zoom without pan | a zoom push with some lift and side push, then the spring-back, pans nothing; after rest, after reset and with zoom locked, lifting pans; from rest, a tie zooms only and a stronger lift or side push pans only | zooming moves the view off its centre |
| Sensitivity, step | sensitivity 2 doubles; a frame time over `MaxStep` counts as `MaxStep`; zero, negative and NaN give no motion | unbounded or invalid frame times |
| Dead zone | 87 of 350 is inside a 0.25 zone and moves nothing; full scale moves fully; 89 is the stretched value | jump at the zone edge; motion inside it |
| Locks, invert | each of pan, orbit and zoom off silences exactly its axes; dominant keeps the first strongest axis; invert flips only its axis; disabled or reset gives no motion | a lock that leaks; invert on the wrong axis |
| Button edges and map | a held button reports once, a release nothing, two bytes name buttons 1 and 9; unknown actions and buttons outside 0 to 63 are refused | repeated or lost presses |
| Settings | a configured navigator saves and loads to equal state and equal text; 16 broken texts are `ErrSettings` and change nothing | half-applied settings |
| `FuzzNavigator`, `FuzzLoadSettings` | see "Hostile input and fuzzing" | NaN or unbounded motion; crafted settings |
| Navigate (session) | on the top-down ortho camera a pan of 1/4 view height moves the target 4 mm; one octave in halves the half height; an orbit step equals the drag of the same angle; zero motion returns false; NaN, infinity and 1e300 keep the camera finite | wrong direction or scale; non-finite camera |
| Model table | the Pro Wireless receiver is `0x256f:0xc632` with 15 buttons; the same product id under the other vendor is absent | lost or confused entries |
| `FuzzDecode` | see "Hostile input and fuzzing" | panics, wrong kinds |
| Navigation through the page | with the fake device: a full push right moves the target toward -X and stops with a zero report; a push away zooms in; Pan off or navigation off leaves the target; button 1 shows the iso view; an assigned button 5 shows the front view; settings reach local storage | reports not reaching the camera; locks ignored; buttons not running |
| Block through the page | `_e2e` replaces `navigator.hid` with a fake device: Connect, reports and their decoded log lines, the summary per id, the descriptor, the no-data hint and its removal, denied, cancelled, disconnect and unplug states | block not following the device |

## Page contract

Lands with `web/index.html`. The tests run the shipped page and the shipped, hook-free program in headless Chrome at
1280 x 800, with the server's `bodies.json` and files served by the test, and read pixels through the page's own
`screenshot()`. The tests wait for `data-layout` on `<html>` before they act, since the page lays itself out after a
viewport change. The phone rows run at 390 x 844 and 844 x 390 CSS px, device scale 3, with touch emulation and
reduced motion, and act through CDP touch events: a tap first checks that the control is the element at its centre,
then waits for the click the browser makes of the tap. Headless Chrome advances CSS animations only when it draws a
frame, so the phone helpers let running animations finish before they measure.

| Test class | Oracle | Catches |
|---|---|---|
| Startup | both listed files load, appear in the panel by name, the status line says loaded without the error class, the canvas centre is not the clear colour and its corner is | startup list ignored; startup errors |
| Empty start | no bodies, and the status line says how to open one | failure with nothing to open |
| Toolbar | projection button toggles and relabels; display and pick menus set the modes; Top puts the eye above the target; Section and Distance show pressed | controls not reaching the viewer |
| Body list | hiding every body leaves the clear colour at the canvas centre; show all restores it; a colour change, isolate and remove change the state and the rows | panel not controlling bodies |
| Selection | a click lists the body and fills readings with volume 1000; Escape clears both; keys typed in the density field change nothing | panel not following clicks; shortcuts firing in text fields |
| Section | On, axis Z and the slider show the flat cap colour at the canvas centre from the top; the value label and flip follow | section controls dead |
| Section readings | On with axis Z lists `Plane 1 · z = 2.5 mm` with `box.dcs`, `section area200 mm²`, `section perimeter60 mm` and `1 region`; a second plane at x = 4 adds 50 mm² and 30 mm; the exploded view empties the block | readings dead or for the wrong plane |
| Section planes | Add plane, the plane menu, Animate and Remove set the planes in the state, the animated offset changes by itself in real time and the other plane stands still | plane controls dead; animation loop not running |
| Exploded mode cue | the slider shows the banner and disables the section and distance controls; the exit button leaves the mode, hides the banner, enables them and keeps the section on | no cue; live controls in the mode |
| Explode | the slider and the axis menu set the factor and direction in the state, and the label follows | explode controls dead |
| Open and drop | the Open input replaces, the Add input appends a STEP file, a drop replaces, a Shift drop appends; a junk file is an error in the status line and the scene stays | file paths not loading |
| Chord field | the field at 2 then 0.5 mm on one `.dcs` gives bodies reporting those chords and more triangles at 0.5; a STEP file reports the field's chord with more triangles at 0.5 than at 2, and 0.01 with the field empty; 100 is an error in the status line and the scene stays | chord never reaching the decoder; STEP read at a chord other than the one shown |
| Chrome | the empty-state card shows only with no bodies; fit-selection and clear-selection are disabled until a click selects; the panel toggle flips `aria-expanded` and hides the panel | page chrome out of step with the scene |
| Hover and help | the cursor over the box centre fills the status bar with a point inside the box bounds and the face name and surface kind, and leaving empties it; `?` and the toolbar button open the shortcut list, Escape closes it and keeps the selection, `?` in a text field does nothing | readout not reaching the page; help swallowing or leaking keys |
| Undo and redo | a display change enables Undo; the button and Ctrl-Z revert it, the Redo button and Ctrl-Shift-Z reapply it; a view command changes neither button | history not reaching the page |
| Downloads | Screenshot gives a PNG blob, Save view a JSON blob named for the format; Load view restores the saved eye | exports that never become files |
| Phone touch targets | portrait and landscape, at start, with each flyout, the More menu, each sheet page and the help open: every visible control is at least 44 x 44 CSS px (a switch's label row; the sheet's drag strip is left out), inside the viewport and not covered at its centre | controls a thumb cannot hit |
| Phone view and style | taps on View then Top put the eye above the target and close the flyout; Fit all and the projection toggle work; Style sets wireframe and body picking and marks the pressed choice | view tools out of reach |
| Phone section sheet | the Section tool cuts and opens the Section page; axis, a drag on the offset slider, flip, Add plane, a plane chip, Animate and Remove change the state; the readings show area and perimeter; the handle snaps the sheet taller and the close button hides it | section controls out of reach |
| Phone clearance | the assembly's blocks measured by two taps list `clearance: block-left ↔ block-right` and 10 mm on the Readings page, every row inside the viewport | a clearance readout that breaks the phone layout |
| Phone density | the Measure tool's Readings button shows the density field in the viewport, at least 44 px tall, unit in the label; a typed 7.85 sets the mass; the page is no wider than the viewport | a density field out of reach |
| Phone face identity | a tap on the rounded box in face mode fills the status line with `rounded-box.dcs: face N (kind)` inside the viewport, and the page is no wider than the viewport | a longer label breaking the phone layout |
| Phone measure and tap | a tap on the box in body mode fills the status line with `box.dcs` and `volume 1000`; Measure turns the tool on and shows the hint, whose Readings button opens the readings page and whose close button turns the tool off | no tap equivalent of the hover readout |
| Phone explode | Explode opens the slider and direction; a drag explodes, a direction tap sets the axis, the banner's Exit leaves; with one body the flyout says it needs two or more and the slider is disabled | an exploded view a phone cannot find or leave |
| Phone scene and history | Scene lists the bodies; the eye hides, show all shows, the target isolates, the bin removes; the colour and chord fields show; the top bar's Undo and Redo bring the body back and remove it again | body and history controls out of reach |
| Phone menu | the More menu's Open, Add files and Load view open their inputs, Screenshot and Save view give PNG and JSON blobs, the theme button cycles and stores the choice, Help lists the tools and closes | page actions out of reach |
| Phone SpaceMouse without WebHID | with `navigator.hid` undefined the Settings page's block says WebHID is unavailable and that phones never have it, Connect is disabled, settings and log are hidden | a SpaceMouse block that looks broken on a phone |
| Phone gestures | with the sheet open and the exploded banner shown, the canvas keeps over 200 px, its centre is the canvas, and a two-finger pinch zooms; the canvas has `touch-action: none` and html and body `overscroll-behavior: none` | page chrome taking the viewer's gestures |
| Phone assembly sample | the Load sample list shows the assembly; a tap opens four bodies named as in the file with the file's colours; the Scene panel lists the four names; a 180-character name stays inside the 390 px row and is cut with an ellipsis; Explode is live | assembly unreadable on a phone; long names pushing the row off screen |
| Phone samples | with nothing loaded and two scenes listed, Load sample shows both with their body counts; a tap on the four-body scene opens the four bodies in order, hides the empty state and leaves the Explode slider live with no one-body note; in landscape the last of four scenes opens with the empty state, not the clipping stage, scrolled; with none listed the button is hidden | sample scenes out of reach; a demo with nothing to explode |
| Phone keep in view | on, opening the sheet changes the saved camera; the More menu's switch turns it off and stores `off`; then opening the sheet leaves the camera unchanged | a refit that cannot be turned off, or a setting not kept |
| Phone rotation | portrait to landscape and back: the dock sits on the bottom edge, then a rail on the right edge with the drawer ending at the rail and the canvas at the drawer, then the dock again; landscape targets pass the size check | a layout that breaks when the phone turns |

Page text from files reaches the DOM only as `textContent`; there is no `innerHTML` in the page.

## Serve command

Remote control tests cover the versioned command schema, authorization (with Tailscale sign-in), request limits, retry
behavior and the log lines (renderer lifecycle, command stages, page reports with the token
replaced and the report limit) in `internal/remote`. `TestRemoteViewer` starts the real server and page, uses the Go CLI to load
a body, moves the camera, checks two PNGs and clears the scene. Run that test with
`DECAD_VIEWER_E2E_BODY` pointing to a gallery export to exercise the same path with a gallery model.

`internal/serve` and `cmd/decad-viewer-serve`, tested with plain `go test`.

| Test class | Oracle | Catches |
|---|---|---|
| Routes and samples | site files at their paths; bodies at `/bodies/<i>` and samples at `/samples/<i>/<j>` with their bytes; `/bodies.json` and `/samples.json` list them in order, empty arrays for none; the caller's slices changed after `New` change nothing served | files served from the wrong path; lists out of order |
| Tailscale options | `-tailscale-user` without `-tailscale-host`, without `-remote`, with an empty login or on a network address is an error; `/remote-config.json` drops `tokenRequired` only for a listed login | a half-configured sign-in accepted; the page asked for a token it does not need |
| Sample scenes | each scene's bodies are the bytes of the corpus file of their name; the first scene has four bodies; an empty `-samples` gives none and a directory without the files is an error | samples drifting from the corpus; a demo with one body |

## Fixtures from the real producer

- ALWAYS build fixtures by calling decad: construct the body, then `export.STEP` or `bodywire.Write`. The real
  producer's bytes go through the real consumer (decad's readers, called through L1).
- ALWAYS write STEP fixtures with fixed header fields: `export.WithSTEPTimestamp(time.Unix(0, 0).UTC())`,
  `export.WithSTEPName(<fixture name>)`, `export.WithSTEPAuthor("decad-viewer")`,
  `export.WithSTEPOrganization("decad-viewer")`. Without them the header carries the current time and every corpus
  hash changes per run. `bodywire.Write` already fixes its own header.
- NEVER hand-write fixture bytes. The one exception is the hostile set, which mutates real producer bytes with a
  documented mutation (see "Hostile input and fuzzing").
- `internal/fixture` owns the catalogue. Each fixture uses the smallest geometry that reaches the branch under test.
  Dimensions are integers in mm so axis-aligned planar bounds are exact on every arch.

| Name | Body | Reaches |
|---|---|---|
| `box` | 20 × 10 × 5 mm extrusion, axis-aligned, corner at origin | planar faces, exact vertices |
| `plate-hole` | 40 × 30 × 4 mm plate with a Ø10 mm through-hole | cylinder face, circular edges |
| `cylinder-rotated` | Ø12 × 30 mm cylinder, axis rotated off every world axis | analytic surface with general placement |
| `cavity` | 20 mm cube, `decad.ShellClosed` with 5 mm wall | two shells, `BREP_WITH_VOIDS`, `DCS2` |
| `cone` | full `Revolve` of a frustum profile Ø20 → Ø10, 15 mm tall | analytic body sent as faceted STEP (`DCS2`) |
| `faceted` | mesh `Union` of two crossing Ø10 mm cylinders | held facets sent as `DCS2` |
| `rounded-box` | the `box` with its four edges along X rounded at 2 mm | tangent fillets, analytic face and edge readings |
| `sheet-open` | open two-line chain (20 mm, then 10 mm) extruded 5 mm | `DCS4`, open-shell STEP |

- `fixture.Build` returns a fresh `*decad.Body` per call. Producer bytes are memoised per process; bodies are not,
  because decad does not document bodies as safe for concurrent use across tests.
- Each fixture has its own test asserting decad's `Volume` and `Bounds` against the analytic value within decad's
  own bound. It catches a decad regression at the source instead of three layers later.
- A fixture that names a frame magic in its row (`cone`, `cavity`, `faceted` → `DCS2`; `sheet-open` → `DCS4`) asserts that
  magic. A decad change that silently moves it to another writer path fails there. If `faceted` does not come out
  as `DCS2`, choose another mesh-Boolean result that does and update the row.

## Committed corpus and dependency bumps

The live fixtures test the pinned decad against itself. The committed corpus tests that files already on disk keep
decoding after a bump.

Layout, under `internal/fixture/testdata/corpus/`, embedded as `fixture.Corpus()`:

- `current/<name>.<step|dcs>`: written by the pinned decad. Every fixture has both. `.dcs` is `bodywire.Write` output
  at `fixture.WireVerificationMM`. `current/assembly.step` is the one assembly file (manifest `assembly: true`),
  written by `export.STEPItems`; it has no `.dcs`, and its bounds are the hand-computed union of the placed parts.
- `compat/<decad-version>/<name>.<ext>`: at most one file per (fixture, format), the oldest producer's. Never
  regenerated.
- `MANIFEST.json`: decad version, Go version, `GOARCH`, `GOAMD64`, and per file: path, fixture, format, sha256,
  bounds in mm, sheet flag.

Checks:

| Test | Runs on | Catches |
|---|---|---|
| `TestCorpusMatchesProducer` | `amd64` only (build constraint); fails unless `GOAMD64` is `v1`, because `v3` fuses multiply-add | producer bytes changed without regeneration |
| `TestCorpusManifest` | all | manifest decad or Go version ≠ `go.mod`; sha256 mismatch; file not in manifest |
| L1 "Corpus decode" | all, and wasm | files from current or older decad no longer decoding |

Under `-update`, `TestCorpusManifest` and the corpus decode test read the corpus from disk instead of the
embedded copy, because the embedded copy was compiled in before the run rewrote the files.

`.gitattributes` marks `testdata/**` as `-text`. Without it the Windows runner's checkout rewrites STEP line
endings and every sha256 fails.

### Bump procedure

Applies to a decad bump and to a Go toolchain bump (`compress/flate` output may change with Go).

1. Put the bump in its own PR. NEVER mix it with feature work.
2. decad: `go get github.com/lestrrat-3d/decad@<commit>` then `go mod tidy`. Go: edit the `go` line in `go.mod`
   and `_e2e/go.mod`.
3. On amd64 with `GOAMD64=v1`: `go test ./internal/fixture -run '^TestCorpusMatchesProducer$' -update`. It
   rewrites `current/` and the manifest. For each changed file with no `compat/` entry for its (fixture, format),
   it moves the old bytes to `compat/<old-decad-version>/`. A Go-only bump leaves the decad version unchanged, so
   the old bytes move to `compat/<same decad version>/`.
4. `go test ./...` and the wasm command (see "CI jobs and time budgets").
5. A `compat/` file that no longer decodes means decad dropped support. Delete it in the bump PR only if that drop
   is intended upstream. Otherwise hand off to decad and do not merge the bump.
6. A crash reproducer waiting on a decad fix is committed in the bump PR that brings the fix, never earlier.

## Hostile input and fuzzing

`SECURITY.md` scope: a crafted file that causes a reachable panic or unbounded resource use.

Deterministic hostile set, in `internal/load`. Each case mutates a real frame or STEP file from the corpus. A
mutation that changes a frame's payload decompresses it, edits it, recompresses it with `compress/gzip`, and
rewrites both length fields, so the case reaches the check it names and not an earlier length check.

| Mutation | Detected by | Expected | Catches |
|---|---|---|---|
| truncate header to 10 bytes | L1 | `load.ErrMalformed` | short-read panic |
| compressed length field > remaining input | L1 | `load.ErrMalformed`, before decad allocates from the field | allocation sized by a header field |
| uncompressed length smaller than real payload (payload unchanged) | decad | `decad.ErrMalformedMesh` | decompression past declared size |
| second gzip member appended inside the frame, compressed length updated | decad | `decad.ErrMalformedMesh` | trailing data accepted |
| `DCS4` vertex count = 2^63 | decad | `decad.ErrMalformedMesh` or `decad.ErrMeshTooLarge`; `AllocBudget` holds | count × size overflow |
| `DCS4` index ≥ vertex count | decad | `decad.ErrMalformedMesh` | out-of-range reads in L3 |
| `DCS4` vertex = NaN | decad | refusal | NaN reaching camera fit |
| frames whose declared sizes sum past `Limits.MaxDecodedBytes` | L1 | `load.ErrLimit` at the first header over the limit | per-frame limit bypassed by many frames |
| STEP entity referencing itself | decad | refusal | infinite recursion |
| input over `Limits.MaxInputBytes` | L1 | `load.ErrLimit` after reading at most the limit + 1 bytes | unbounded read into memory |
| STEP body over `Limits.MaxTriangles` | decad via `decad.WithMaxMeshTriangles` | `decad.ErrMeshTooLarge`; `AllocBudget` holds | GPU-side out-of-memory |
| wire body over `Limits.MaxTriangles` | decad via `decad.WithMaxMeshTriangles` on `Tessellate` | `decad.ErrMeshTooLarge`; `AllocBudget` holds | over-limit bodies reaching L3; limit applied after the allocation |

- The "Expected" column for decad rows states the sentinel decad returned at the decad version that added the
  row. A decad bump that changes a sentinel updates the row in the bump PR.

Allocation checks use `vtest.AllocBudget(t, budget, fn)`, which measures the `runtime.MemStats.TotalAlloc` delta.
Budget = 4 × the relevant limit (decompressed buffer, parsed model, one copy). A test using it is top-level and
never calls `t.Parallel`, so no other test in the binary runs during the measurement.

Fuzz targets:

| Target | Package | Input | Asserts | Catches |
|---|---|---|---|---|
| `FuzzLoadWire` | `internal/load` | bytes; seeds = every `.dcs` in the corpus | no panic; error or result; coordinates finite; indices valid; triangles ≤ limit; `AllocBudget` with budget 4 × `Limits.MaxDecodedBytes` | decoder panics, decompression bombs |
| `FuzzLoadSTEP` | `internal/load` | bytes; seeds = every `.step` in the corpus | same, with triangle limit via `decad.WithMaxMeshTriangles` | STEP parser panics, recursion |
| `FuzzMeshPrep` | `internal/meshprep` | bytes → vertex and index arrays → `decad.NewMeshBody`; refusal ends the case | no panic; output invariants | prep panics on degenerate meshes |
| `FuzzCameraEvents` | `internal/scene` | bytes → event sequence | camera finite; basis orthonormal within `vtest.Bound` | NaN propagation, gimbal flips |
| `FuzzSessionInput` | `internal/session` | bytes → pointer, wheel and key events on both projections, and `Navigate` steps | camera finite; basis orthonormal within `vtest.Bound` for the sequence length | NaN propagation, gimbal flips, gesture state corruption |
| `FuzzDecode` | `internal/spacemouse` | report id and bytes | no panic; an error is `ErrShort` or `ErrUnknown` with a `KindUnknown` report; a result has the kind of its report id and a description | panics or a wrong kind on odd reports |
| `FuzzNavigator` | `internal/spacemouse` | report, dead zone, sensitivity, flags | motion finite and within the rates times the capped step | NaN or unbounded motion |
| `FuzzLoadSettings` | `internal/spacemouse` | settings text | `ErrSettings` with state unchanged, or a configuration in range that saves and loads to the same text | crafted settings |
| `FuzzRestoreView` | `internal/session` | bytes → `RestoreView` on a two-body session | no panic; the camera is finite with a basis; a frame draws and the view saves | crafted saved views |
| `FuzzPick` | `internal/pick` | ray floats incl. NaN/Inf | no panic; BVH and brute force agree; any hit parameter finite and ≥ 0 | NaN hits |

- `FuzzLoadWire` passes a small `Limits.MaxTriangles`. decad refuses a mesh past it before sampling, which bounds the
  mesh allocated for a valid-looking frame.
- Local fuzz runs pass `-fuzzminimizetime 3s`. The default 60 s minimisation shows as a stalled exec count.
- Seeds come from `f.Add` over `fixture.Corpus()`. Commit only crash reproducers under `testdata/fuzz/<Target>/`;
  `go test` then replays them on every run.
- PR CI replays seeds and reproducers only (plain `go test`).
- `.github/workflows/fuzz.yml` runs weekly and on dispatch: one matrix job per target,
  `go test -run '^$' -fuzz '^<Target>$' -fuzztime 10m -fuzzminimizetime 30s -parallel 2 ./<package>`,
  `timeout-minutes: 30`. On failure it
  uploads `testdata/fuzz/<Target>/` as artifact `fuzz-<Target>`. Each new fuzz target adds a matrix entry.
- A crash inside decad's reader → hand-off file to decad (see "Rules"), then "Bump procedure" step 6.

## Floating point across platforms

The Go compiler fuses `x*y+z` on arm64 and on amd64 with `GOAMD64=v3` or higher. It does not fuse on default
amd64 (`v1`) or wasm. The CI matrix covers both: ubuntu and windows are amd64 `v1`, macOS is arm64. Results may
differ in the last bits across archs.

- NEVER pin a float literal observed from a run, as an expected value or as a tolerance.
  `TestNoLiteralTolerances` enforces the tolerance half.
- Exact equality (`require.Equal`) only when every input is a small integer or dyadic fraction and every operation
  on it is exact in binary64. Say so in a comment. Build axis-aligned camera bases directly; `math.Cos(math.Pi/2)`
  is not 0.
- Otherwise use `vtest.Bound(scale, ops)` = `ops × 2^-52 × scale`, where `scale` is the largest magnitude feeding
  the computation and `ops` the count of rounding operations on the longest path. One fused op changes rounding by
  at most the same amount, so the count covers FMA.
- A decad `Measurement` or `Box` bound is used as decad reports it.
- Integer outputs derived from float comparisons (edge counts, crease splits, tie-breaks) must be identical on every
  arch. Choose fixture angles and pick rays far from thresholds or on exact dyadic values.
- Same-arch determinism is required and tested (L2–L4 "Determinism"). Cross-arch bit equality is not required.
- Where cross-arch equality matters in production code, force rounding with an explicit conversion
  (`float64(x*y) + z`), which the spec forbids fusing.

## Headless rendering in CI

| Option | Cost | Catches | Decision |
|---|---|---|---|
| Structural assertions on the draw list (L4) | low; all 3 OSes and wasm; exact | wrong buffers, ranges, state flags, matrix layout | ALWAYS |
| Pixel probes on real WebGL2 in headless Chrome (L5) | one linux job, ~2–3 min; needs `_e2e` module + chromedp | pipeline state, shader, DPR, Y-flip, depth bugs in the shipped path | ALWAYS |
| Golden images with tolerance | stored images; churn on every Chrome/SwiftShader or shading change; reviewers re-bless without reading | anything, but explains nothing | NEVER as a gate |
| Go reference rasteriser executing the draw list | a second renderer to maintain | bugs in a model of the GPU, not the GPU | NEVER |

- Probes are property checks at chosen pixels (see "L5 contract"). They follow solidlens's approach of asserting
  pixel values at known positions, not whole-image comparison.
- NEVER compare whole images byte-for-byte. NEVER commit screenshots as test expectations.

## CI jobs and time budgets

| Job | Command | Runs | Budget (wall, incl. setup) |
|---|---|---|---|
| `test` (matrix of 3 OSes) | `go test -v -timeout 10m ./...`, plus `go test -race -timeout 10m ./...` on ubuntu | every PR | 5 min |
| `wasm` | `PATH="$(go env GOROOT)/lib/wasm:$PATH" GOOS=js GOARCH=wasm go test ./internal/...` | every PR | 5 min |
| `browser` | `go -C _e2e test -v ./...` | every PR | 4 min |
| `lint` | golangci-lint, `go vet ./...`, `go vet` for `js/wasm`, and both again in `_e2e/` | every PR | 5 min |
| `verify` | `go mod tidy` in both modules leaves no diff | every PR | 2 min |
| `fuzz.yml` | see "Hostile input and fuzzing" | weekly + dispatch | 30 min per target |

- Any single test ≤ 5 s under `-race` on ubuntu. Over budget → shrink the fixture first, then split the test.
- Measure test durations from the `--- PASS: Name (x.xxs)` lines in CI logs (`-v`). NEVER time tests locally to
  decide a split.
- No test sharding exists. Add a sharded matrix only when one package still exceeds the job budget after the two
  steps above.
- `_e2e/` is a nested module so chromedp and its dependencies stay out of the viewer's `go.mod` and govulncheck
  scope. `go list ./...`, `go test ./...` and the root lint never see it.
- The `lint` job also runs `golangci-lint` and `go vet ./...` in `_e2e/`, and `go vet ./smoke/` there with
  `GOOS=js GOARCH=wasm`, because `_e2e/smoke` is built only for `js && wasm` and the default-target vet skips it.
- The browser test builds the wasm program once in `TestMain` into a temporary directory, copies `wasm_exec.js` from
  `$(go env GOROOT)/lib/wasm/`, and serves both over `httptest.NewServer`. Each test reuses that build.
- The browser test starts Chrome through chromedp with `headless`, `use-angle=swiftshader` and
  `enable-unsafe-swiftshader`, and always passes `NoSandbox`, because user-namespace limits on runners and containers
  stop a sandboxed Chrome from starting. The `CHROME_BIN` environment variable overrides the Chrome binary path.

## Out of scope

- Proving decad's geometry. decad's own tests own it. Viewer tests check decad only where the viewer consumes it.
- Reading analytic conical STEP surfaces: no real decad producer writes one.
- How shading looks (aesthetics). Probes only distinguish regions.
- GPUs and drivers on user machines. CI renders on SwiftShader only.
- Browsers other than Chrome, and browser runs on macOS or Windows.
- STEP files from producers other than decad, and STEP assemblies beyond the refusal test.
- Frame-rate or memory benchmarks as CI gates.
- UI layout, styling, text and accessibility beyond the behaviours in "Page contract".
- Fuzzing on PRs beyond replaying committed inputs.
