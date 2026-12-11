# Dependencies and the release cascade

dun builds on Go modules and runs two tools. Each has its own repo and its
own Claude session that owns it. dun asks the owner; it does not tag, push or
edit another repo unless the owner (Carl) says so. The procedure is the
`/release` skill (`.claude/skills/release/SKILL.md`).

| | kind | how dun pins it | owner session | aw4 project |
|---|---|---|---|---|
| agentkit | Go module (engine) | `go.mod` | agentkit-f2 (changes go through it, not committed by dun) | — |
| openai-claude-api-shim | Go module (dun imports it directly) | `go.mod` | agentkit-f2 | — |
| poly-lsp-mcp | binary, spawned (shared daemon) | `release/supported.go` + `release/deps.json` | poly-lsp-mcp-1c | poly-lsp-mcp |
| raglit | binary, spawned | same | raglit-a4 | raglit |
| corrallm | the gateway, not pinned | — | corrallm-2c | — |

Session names are as of 2026-11-08; `ListAgents` shows the current ones.
mcpshell was a dependency until 2026-11-30 (decisions.md, "mcpshell and eval
removed").

## What each pin means

- `go.mod`: the agentkit version dun compiles against. A `replace` to
  `../agentkit` is never committed (worktrees cannot resolve it, `decisions.md`).
- `supported.go` `Min`: the oldest tool version dun works with. Raise it only
  when dun starts depending on a flag or behaviour. The comment beside it
  names that dependency.
- `supported.go` `Recommended`: the version dun was tested with. `dun doctor
  --fix` installs it into `$DUN_HOME/tools/<tool>/<version>/<goos>-<goarch>/` (go install on a
  build that is not a release). It must be a tag or a pushed pseudo-version, never
  `latest`.
- `deps.json`: each tool's release tarballs (url, sha256, size) at its
  `Recommended`. Release builds embed it, and download from it on `doctor --fix`
  and when a session first needs a tool (`internal/mcpserver/tools.go`);
  `supported_test.go` checks the two
  agree. It is filled by hand (Makefile, `release:` comment).

dun also probes the tool at run time (`speaksIndex` markers in
`internal/harness/indexstate.go`), so a newer feature can be used before the pin moves.

## The cascade

Order: agentkit, then the tools (independent of each other), then dun.

1. **Ask.** Send each owner session one message: pending or active work, a
   release planned, breaks for dun's use. Read `git log <last tag>..origin/main`
   and `gh run list` yourself first so the question is specific.
2. **agentkit.** If dun needs unreleased agentkit commits: Carl approves, push,
   tag `vX.Y.Z`, then `go get github.com/iodesystems/agentkit@vX.Y.Z` in dun.
3. **Tools.** The owner tags and uploads the tarballs. Then in dun:
   set `Recommended` (and `Min` if needed) with a comment saying what the
   version brings, fill `deps.json` from the published tarballs, run
   `go test ./release/` and `make test`.
4. **dun.** Commit the pins (`chore(release): …`). Tagging dun is Carl's call.
   Then `make stage VERSION=vX.Y.Z` builds and uploads a draft release with
   an unsigned manifest, and `make release VERSION=vX.Y.Z` has it signed
   through websign (Carl approves in his browser, 1Password filling the key)
   and publishes it; it checks the draft against the tag before signing, and
   the signature after.
   v0.1.1 (2026-10-25) was the first signed release; v0.1.0 is a tag with no
   release (its run failed in tests).

dun-acp (the gateway and the hostless app, `cmd/dun-acp`) is part of dun's
release, not a release of its own (Carl 2026-12-11): `make dist` builds its
archives beside dun's, the one manifest lists both, and the one signature
covers both. Every installed dun-acp (the hz box, each host install.sh set
up) installs a published release by itself within the hour, so publishing a
dun release deploys it (docs/relay.md "Updating"). Its desk's npm packages
are in the release's notices and license check (`make notices`).

Nothing in the cascade pushes or tags without Carl saying so for that repo.
