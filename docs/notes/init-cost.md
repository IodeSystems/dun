# Package-init cost: measured, mapped, and which levers exist

Question: dun processes pay ~60 ms of package init before main (chroma lexers,
chroma styles, jsonschema). Can that be made lazy (sync.Once at first use), or
is the real lever import structure? Measured on base main@9b0bd54d8, answered
with the test plan `testplans/st_1m9kvat1a92sbn2hb9tf45.md` (blocks 1–6; the
inittrace log and the ranked top-25 are its artifacts).

## Measured

`go build ./cmd/dun`, then `GODEBUG=inittrace=1 dun -version` (the shortest
exit path; every subcommand, including dunctl, runs the same linked binary, so
the package init is identical for all of them):

- **89.5 ms total** across 350 package inits on this machine (the issue's ~60 ms
  was a 2026-12-11 build; machine-dependent, same offenders).
- Top packages by init clock:
  | ms | package |
  |---|---|
  | 15.0 | github.com/santhosh-tekuri/jsonschema/v6 |
  | 13.0 | github.com/alecthomas/chroma/v2/styles |
  | 12.0 | github.com/alecthomas/chroma/v2/lexers |
  | 11.0 | github.com/danielgtaylor/huma/v2 |
  | 5.3 | dun internal/outline (own code) |
  | 4.8 | yuin/goldmark/parser |
  | 3.1 | protobuf/reflect/protodesc |
  | 2.9 | dun internal/mcpserver (own code) |
  | 2.8 | odvcencio/gotreesitter |

## Import paths (go mod why -m / go list -f, blocks 4–6)

- **chroma/lexers + chroma/v2 (→ styles)**: `cmd/dun` (main.go) → `internal/tui`.
  Two sub-paths: `internal/tui/execstep.go` imports `chroma/v2/lexers`
  directly, and `internal/tui` → `bubbleteandmd` → `chroma/v2` (+ `formatters`).
  Removing one still leaves the other; chroma is linked as long as `internal/tui`
  is linked.
- **jsonschema/v6**: `cmd/dun` → `internal/dundcli` → `internal/dundapi` →
  `gwag/v2/gw/gat` → `kin-openapi/openapi3` → `jsonschema/v6`.
- **huma/v2**: `cmd/dun` → `internal/dundcli` → `internal/dundapi` → `huma/v2`
  (direct import).
- `cmd/dun` imports both `internal/tui` (the TUI subcommand) and
  `internal/dundcli` (`dun ps`, `dun dund`). **dunctl is the same binary**,
  dispatched on argv0 (`isCtlName`, cmd/dun/cmd.go) — so every model-bash dunctl
  call links and inits the full TUI + server-API stack it never uses.

## Is the issue's fix (sync.Once at first use) achievable? No.

- The chroma lexers/styles registry build and jsonschema's meta-schema compiles
  are `init()` **inside the dependencies**; a package's init runs before main
  whatever dun calls at runtime, and sync.Once cannot defer an imported
  package's init. The Go linker strips unused *functions*, not linked packages'
  inits.
- Dun-side eager work is not the cost: `warmAnswerRenderer`/`initMarkdownStyle`
  (internal/tui/render.go:40) run only when the TUI starts, not at package init;
  `internal/mcpserver`'s init registers two builtins. There is no dun-side
  startup code triggering schema compiles or lexer registration on short paths.
- Therefore the only dun-side lever is **(a) import structure**: keep the heavy
  packages out of the link of short-lived commands.

## Candidate changes, with feasibility

1. **Separate `cmd/dunctl` binary** (imports only internal/ctl + mcpx/cli, not
   internal/tui or internal/dundapi). Removes chroma (25 ms), huma (11 ms) and
   jsonschema (15 ms) from every dunctl call — the highest-frequency short
   command. Feasible in dun: the argv0 split already exists; it becomes a link
   split. Unverified: internal/ctl's own import footprint — if it reaches
   harness/mcpserver, some own-package init (outline, mcpserver) stays.
2. **Split shared types out of internal/dundapi** so `internal/dundcli` (the
   `dun ps` / `dun dund service` client path) no longer links the whole server:
   huma + gwag/gat + kin-openapi + jsonschema (~40 ms) would drop from `dun`
   subcommands that are not the daemon. The `dund` daemon itself keeps them.
   Feasible but a moderate refactor: dundapi is one package today.
3. **`dun --engine` start (0.17–0.24 s)**: same binary, same init — helped only
   by 1+2. A single binary cannot un-link tui/dundapi for some argv; build-tag
   surgery would be worse than a separate binary.
4. **Dun-own lazy init** (small): `internal/outline`'s 5.3 ms is package-level
   map/regexp literals (js.go, markdown.go, markup.go, toml.go, rules.go,
   skip.go) — lazy-able with sync.Once, but only reachable via harness/tui
   paths. `internal/mcpserver` 2.9 ms likewise. Worth doing only alongside 1–2.

Recommendation for the dev subtask: (1) then (2); drop the sync.Once framing
from the issue — it cannot work for dependency inits, and the measurement above
is why.