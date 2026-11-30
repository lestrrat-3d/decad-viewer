# decad-viewer

A viewer for solids and sheets built with [decad](https://github.com/lestrrat-3d/decad).

The viewer reads decad's read-only binary body interchange and STEP output.
It lives in its own repository so that decad stays a library with no
rendering or UI dependencies.

## Status

The viewer loads binary body frames written by decad's `bodywire.Write`, and STEP files written by decad's
`export.STEP`, and shows them in a browser with WebGL2. It shows several bodies with a colour and visibility each. It cuts sections with a capped cross-section (C toggles it). It measures distances between points (D toggles the tool), faces, edges and bodies. It exports a PNG screenshot and
saves and restores the view as JSON.

Controls:

- Drag orbits. Shift-drag, middle-drag or right-drag pans. The wheel zooms about the cursor.
- Touch: one finger orbits, two fingers pinch-zoom and pan. Trackpad: two-finger scroll pans, pinch zooms.
- Click selects the edge near the cursor, else the face; shift or ctrl-click adds, a click on nothing clears. The
  cursor highlights what a click would select. Z fits the selection, Escape clears it.
- Keys: 1 to 7 front, back, left, right, top, bottom, iso. F or Home fits. P toggles perspective and orthographic.
  Arrows orbit, shift plus arrows pan, plus and minus zoom. M cycles shaded with edges, shaded, wireframe and
  hidden line.

To try it, from the repository root:

```
go run ./cmd/decad-viewer-serve -body internal/fixture/testdata/corpus/current/plate-hole.dcs
```

Then open the printed address. The page also opens other `.dcs` and `.step` files from its file input.

## License

[PolyForm Noncommercial 1.0.0](LICENSE).
