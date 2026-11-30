# CLAUDE.md

Guidance for working in this repository.

## What this is

A viewer for solids and sheets built with decad. It consumes decad's public
output only: the read-only binary body interchange and STEP export.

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

## Open decisions

- The test strategy is not designed yet. Decide it before adding rendering code.
- The display technology (native window, browser, or WASM) is not chosen yet.
