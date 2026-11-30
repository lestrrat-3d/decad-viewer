# decad-viewer

A viewer for solids and sheets built with [decad](https://github.com/lestrrat-3d/decad).

The viewer reads decad's read-only binary body interchange and STEP output.
It lives in its own repository so that decad stays a library with no
rendering or UI dependencies.

## Status

The viewer loads binary body frames written by decad's `bodywire.Write`, and STEP files written by decad's
`export.STEP`, and shows them in a browser with WebGL2: orbit, pan and zoom. It has no picking, sections or
measuring.

To try it, from the repository root:

```
go run ./cmd/decad-viewer-serve -body internal/fixture/testdata/corpus/current/plate-hole.dcs
```

Then open the printed address. The page also opens other `.dcs` and `.step` files from its file input.

## License

[PolyForm Noncommercial 1.0.0](LICENSE).
