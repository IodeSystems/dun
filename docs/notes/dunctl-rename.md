---
question: If `dunctl rename` existed, where would its title persist, and what surface would show it?
source: code read at dun main@bf3db2aeafa01f06b6317e9439c4aa1c2c6a62c9 (base of branch aw4/st_1ma9xe1tn1ggve447w6wpp); sibling implementation subtask st_1ma9xzbsb152dp142r84kg (CLI: dunctl rename verb, positional and --title)
---

# Where a dunctl rename would persist, and what would show it

## Short answer

There is no `dunctl rename` on base, and there are **two different
"session names"** in the tree. A new verb cannot just write to one of
them without choosing, because the two systems persist differently and
show on different surfaces:

1. **The gateway/desk title** — persisted in the ACP gateway's
   `<home>/titles.json` (plus a `session_info_update` in the session
   log when the gateway holds the session). Shown by the desk's
   sidebar / `/sessions` list and delivered live to open desks.
2. **The dund peer name** — not stored at all. It is derived on every
   listing as `<folder>:<hhmmss>` from the workspace and the session
   id. Shown by `dunctl session` / `dunctl sessions`, `dun_list`, and
   `dun_msg` addressing.

`dunctl` runs inside the harness (`internal/harness`), which has no
path to the gateway's `titles.json` and no gateway address. So a
`dunctl rename` handler would need a new bridge to one of the two
systems; neither is reachable from `internal/harness` today.

## 1. The gateway/desk title (the rename that exists)

### Writers

- **`dun_rename`** — an ACP/MCP tool offered by the gateway, not a
  `dunctl` verb: `internal/acpgw/loops.go` (`loopTools`, `loopTool`
  case `"dun_rename"`) calls `Agent.rename` (`internal/acpgw/names.go:181`).
- **Desk Rename…** — the sidebar row menu in `desk/src/nav/SessRows.tsx`
  (`RenameField`, `maxLength={40}`) calls `renameSession`
  (`desk/src/recent.ts:351`), which POSTs `{agent, sessionId, title}`
  to `sessions/rename`. The gateway handler is
  `serveSessionsRename` (`internal/acpgw/sessions.go:168`, registered
  at `internal/acpgw/server.go:188`) and it calls
  `Agent.renameByPerson` (`names.go:221`).

### Persistence

`Agent.rename` (`names.go:181-198`) and `renameByPerson`
(`names.go:221-236`) do, for a session the gateway **holds**:

- set `s.title` in memory and set `s.nudged` (a named session gets no
  rename nudge);
- record a `session_info_update` (`titleUpdate`, `names.go:154`) in
  the session's log via `s.record(u)`;
- broadcast the same update to every desk on the session via
  `s.broadcast(u, nil)`;
- write `<home>/titles.json` via `titleStore.set` (`names.go:92-104`),
  keyed `"<agent>:<sid>"`, with `by: "dun_rename"` or `by: "person"`.

For a session **only in the logs** (not held), `renameByPerson`
skips the log/broadcast and writes `titles.json` only. `titles.json`
is what makes the title survive a gateway restart and a
`session/load` replay: `gatewayTitle` (`names.go:201`) re-sends the
kept title after a load, and `/sessions` overrides the title scanned
from the log with `titles.get` (`sessions.go:244-246`).

Titles are normalised by `titleOfArg` (`names.go:51`): whitespace
collapsed to single spaces, one line, capped at `titleMax = 40`
runes. `serveSessionsRename` refuses an empty normalised title with
400 `"a title"`; `dun_rename` answers `title: give one (3 words or
fewer)` (`loops.go`).

This is covered by `TestRenameByThePerson`
(`internal/acpgw/names_test.go:138`): held-session rename reaches the
desk socket and `/sessions`, an empty title is refused, the title
survives a gateway restart, and a logged-only session is renamed in
`titles.json` and replayed on load.

### Surfaces

- **Desk sidebar / session list**: `desk/src/nav/model.ts` — a row's
  `title` is its title else its folder's name (`hosts.ts
  sessionName`); `shortTitle` shows at most three words. The list is
  built from `/sessions` rows (`loggedSession.Title`,
  `sessions.go:37`).
- **Open session windows**: the live `session_info_update` broadcast
  (`rename` above), as an agent's own title reaches them.
- **`/sessions` API**: `row.Title` (log scan, overridden by
  `titles.json`).

## 2. The dund peer name (what `dunctl session` shows)

`dunctl session` (`session.show`) prints `name <row.Name>` where
`row` comes from `PeerLink.List` (`internal/harness/sessionctl.go:95-100`,
`rootRow`). The name is **derived, not stored**:
`nameSessions` (`internal/dund/peer.go:288`) sets each row's
`Name = folder + ":" + timeOfID(id)` — the workspace's base name and
the time-of-day part of the session id (falling back to the bare id
on collision). `dund`'s `Peers` (`peer.go:158`) calls it on every
listing, and `sessionNames` (`internal/dund/schedule.go:730`) reuses
it for `dun_msg`/`dun_list` addressing.

So there is no file, table, or field a rename could write today.
Renaming this name would require new persisted storage in `dund`
plus a change to `nameSessions` (or a stored-name override consulted
by it), and the change would show in every consumer of `Peers` /
`sessionNames`: `dunctl session`, `dunctl sessions`
(`sessionctl.go:182`), `dun_list`, `dun_msg`, and `dund`'s schedule /
your-asks name lookups.

## 3. What `dunctl` is today, and why neither system is reachable

- The verb table is `Verbs` in `internal/ctl/cli.go:184`. The
  `session` group has only `show` (the group default) and `parent`
  (`cli.go:321-322`); there is no `rename` verb or alias, and
  `Parse` (`cli.go:565`) rejects an unknown group verb with
  `dunctl <group>: no verb "rename"`.
- The client sends the verb's `Method` over the harness socket
  (`cli.go:793`); handlers are registered in
  `internal/harness/ctl.go:450` (`sessionHandlers`) and
  `internal/harness/sessionctl.go:38-40` registers only
  `session.show`, `session.parent`, and `sessions`.
- `internal/harness` has **no reference** to `titles.json`,
  `acpgw`, `/sessions/rename`, or `session_info_update` (grep:
  only a doc comment). A handler there cannot write the gateway's
  store, and `dund` exposes no rename op through `PeerLink`
  (`internal/harness/peers.go:45-48` — `List` and `Send` only).

## 4. Consequence for the sibling verb

The sibling (`st_1ma9xzbsb152dp142r84kg`: positional and `--title`,
one-line missing-title error) must pick one target before it can
write code:

- **Gateway title**: add a harness → gateway bridge (HTTP
  `POST /sessions/rename` needs the gateway's address, auth, and the
  `agent` + gateway `sessionId` for the harness's own session —
  none of which the harness currently knows), then the desk sidebar,
  `/sessions`, and open windows show it, via the `names.go` path
  above. Persistence: `titles.json` (+ log when held).
- **dund peer name**: add a persisted name store in `dund` and a
  peer op to set it, then `dunctl session`/`sessions`, `dun_list`,
  and `dun_msg` addressing show it. `titles.json` is not involved.

The parsing half needs no new mechanism: a `Pos: true, Required:
true` param named `title` already accepts both `dunctl session
rename "X"` and `dunctl session rename --title "X"` — a flag naming
a positional param sets it (`cli.go:638`, comment `--title "x" for
the positional title`). Note the current missing-required-positional
error (`cli.go:699`) appends the full `Usage()` plus example, so a
strictly **one-line** missing-title error is a deliberate change to
that error path, not the default behaviour.

## Verification

- Grep on base: no `rename` match in `internal/ctl`; `session`
  group = `show`/`parent` only.
- `go test ./internal/ctl/ -run TestParse -count=1` (6 passed) and
  `go test ./internal/acpgw/ -run TestRename -count=1` (5 passed),
  run separately through `dun.test.run` for this node.
