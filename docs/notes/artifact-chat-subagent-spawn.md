# Linked-file artifact chat: spawn path and ownership record

Research only — no code changed. Read at `main@a47015ea0`
(branch `aw4/st_1macsrkzz0qeks51502p6e`, 0 commits of its own).
For the delta "A file linked from a chat can be chatted with as an
artifact, owned through its parent session" (specs
`sp_1macrs3ec76z7ct2vembqx`, `sp_1macrs3ec3prn09xthnbqf` under feature
CA, `f_1ma0w2v9qbr8f9mfqtbxpa`) and its four dev subtasks: desk offer,
command-layer spawn, gateway bind, and recording the chain.

Short answers:

1. **One spawn mechanism exists, and a desk chat cannot reach it as
   written.** A sub-agent is a second in-process `Harness`
   (`internal/harness/subagent.go:31-36`), started only through
   `spawnAgentFor` from `agentStart` (step, `conduct.go:730`) or
   `agentStartBrief` (brief, `agents.go:97`). Both are reached from
   inside a running session — the `agent` tool / `dunctl agent run`
   issued by the session's own agent — not from any desk/gateway
   entry point. There is no person-initiated spawn call in the
   command layer or the gateway today.
2. **"Hosted `<parent>.<n>`" is not a second spawn path.** It is the
   same in-process child, given a session surface only when the
   parent runs under dund: `cmd/dun/main.go:1073-1080` sets
   `cfg.Host = newChildHost(...)` only inside `underDund()`, and
   `childConfig` (`subagent.go:737-745`) calls
   `host.Wire(ChildSessionID(pid, num), &cfg)` only when
   `cfg.Host != nil`. Standalone, `Host` is nil and the child is
   "no session of its own" (`internal/harness/childid.go:64-68`).
   The id is `parent + "." + n` (`childid.go:20-22`); the transcript
   is `<parent>.sub<n>.jsonl` beside the parent's
   (`childid.go:36-46`).
3. **No gateway document-bind exists on main.** `internal/acpgw`
   has no document-bind handler: its `bind` hits are MCP-token
   binds (`browsermcp.go:138-157`, `mcpx.go:179-181`), and its
   artifact surface is read/edit of plan items via
   `/plans/living/*` (`living.go:1-25`: `file`, `raw`, `script`,
   `pause`, …), keyed by `(session, key)`. The CA subtask
   `st_1ma129jkp9hdfjx5zxh6yf` failing to land is consistent with
   this: there is nothing on base for the gateway-bind subtask to
   build on. The existing "chat with artifact" for asks does not
   bind anything either — it re-attaches the asking session
   (`desk/src/plans/AskFullView.tsx:96-104`, `discuss` →
   `store.attachSession(host, x.agent, x.sessionId, x.cwd)`;
   header comment: "discussing an ask is talking to its session,
   no fork"), and `ArtifactView` is layout only
   (`desk/src/artifact/ArtifactView.tsx:1-6`).
4. **"(session, chat[])" is not recorded anywhere.** What exists
   is per-child, not per-chat-chain: the child's own transcript
   (`<parent>.sub<n>.jsonl`) plus a sidecar `<parent>.sub<n>.agent.json`
   holding `agentRecord` — state, model, prompt, `CallID`, stop
   reason, discuss fields (`subagent.go:1627-1675`,
   `agentFile`/`saveState`). `agentSpawns` reconstructs
   spawning-call → child-number from those sidecars
   (`subagent.go:1677-1694`). Nothing records a file/document,
   a link, or a list of chats under a session; the parent→child
   link is implicit in the id and filename, not stored as a chain.

## What the dev subtasks must therefore decide / build

- **Spawn entry point (command layer).** The brief-child path
  (`agentRunBrief` → `agentStartBrief`, `agents.go:58-114`) is the
  closest template: no step, no plan edit, brief is the whole
  first message. But it is invoked from the session's own tool
  surface and refuses a child spawning a child
  (`agents.go:59-61`, `spawnAgentFor` `subagent.go:888-891`).
  A desk-initiated artifact chat needs a new entry that reaches
  `spawnAgentFor` (or `agentRunBrief`) from outside the session's
  turn — e.g. a gateway → dund → engine request naming the parent
  session, the file, and the brief — and must decide whether the
  child is hosted-only (under dund) or also spawnable
  standalone, where it would have no session id of its own.
- **Ownership is derivable, not recorded.** Under dund the chain
  parent → `<parent>.<n>` is recoverable from the session id
  (`ParseChildID`, `childid.go:28-34`) and the sidecar. The
  spec's "recorded as a session with its chats (session, chat[])"
  needs a new record: at minimum the bound file/document, the
  spawning link, and the child number, stored where a resume
  (parent restart → `restoreAgents`) can re-derive it. Do not
  assume `agentRecord` carries it — it does not.
- **Gateway bind is greenfield.** The bind subtask must add the
  endpoint and the record it writes; `/plans/living/raw` (409 on
  stale version, `living.go:19-20`) is the nearest precedent for
  version-guarded document writes, but it binds a plan item by
  `(session, key)`, not a linked file to a sub-agent session.
- **Desk offer.** The file-link offer can reuse the ask path's
  shape (`ChatPane`/`ArtifactView` with a `skey` into
  `SessionTile`, `desk/src/artifact/ChatPane.tsx:1-10`) once a
  child session id exists; today a resolved file link has no
  such `skey` to attach to.

## Risks

- Spawning from outside a turn bypasses `spawnGated`'s
  queueing/bounds as currently wired (`agents.go:88-95` for
  briefs); the new entry must go through the same gate or
  re-implement `residentCheck` (`subagent.go:894-896`).
- A child gets no `ask_user` and no `agent` tool by construction
  (`subagent.go:40-48`, `childConfig` nils `cfg.Ask` at
  `subagent.go:720`): an artifact chat that needs to ask the
  person must route through its parent/hosted session, not the
  child directly.
- `cfg.Host` wiring copies the parent's callbacks only for a
  hosted child (`subagent.go:737-745`); a non-dund parent's
  artifact chat would be invisible as a session until resumed
  under dund.
