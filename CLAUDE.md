# CLAUDE.md

Guidance for working in this repository.

## What this is

A viewer for solids and sheets built with decad. It consumes decad's public
output only: the read-only binary body interchange and STEP export.

## Read before you write

| Before writing | Read |
|---|---|
| Tests, fixtures, fuzz targets or CI test jobs, or code in any viewer layer | `agent-docs/testing.md` |
| Adding a package, changing a layer's public surface or the data flow | `agent-docs/design.md` |

## Hard rules

- NEVER import decad internals. Use only decad's public API and its documented
  interchange formats.
- Layering is `decad -> sketch -> r3 -> units`. This module sits above decad
  and is never imported by any of them.
- Tests use `testify/require` (never `assert`) and `t.Context()`.
- Docs state current state only. No changelogs, no "was X, now Y".

## Verification

```
go test ./...
go vet ./...
golangci-lint run
```

## Decisions

- Display technology: Go compiled to WASM, drawing with WebGL2 in a browser. The pure-Go software rasteriser,
  presented as a framebuffer, is the fallback.
