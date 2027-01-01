# Instant open on base: what is delivered, what proof is missing

Base: main@696ee2e6a6a1fd3dd72600838057c4dba95cc70f (branch cut, 0 behind).
Method: read base files and specs; ran one desk test-plan block (see
"Verification"). "Delivered" below means code and a named test are present
on base. It does not mean the test was verified passing in this session:
it was not (see "Verification").

## Mechanism present

- Device-made ids: `desk/src/sessionid.ts` `newSessionId` /
  `isDeviceSessionId` and `proto/sessionid.go` `ValidDeviceSessionID` /
  `NewDeviceSessionID`: `YYYYMMDD-HHMMSS-` + eight of `[0-9a-z]`, never
  all digits.
- Host accepts them: `internal/dund/service.go` `CreateNamed` (line 347)
  checks `proto.ValidDeviceSessionID`; `internal/acpgw/agent.go`
  `checkDeviceSid` guards `session/new`.
- Open at once: `desk/src/store.ts` `startSession` (line 1309) makes the
  id, writes the session record and window, then calls `beginStart`
  without awaiting it; `beginStart` runs `session/new` under that id and
  drains the queue on answer. A host that names the session itself
  triggers `rekey` and `moveKept`.
- Queue kept on the device: `desk/src/keptqueue.ts` `readKept` /
  `writeKept` / `reconcile`, prefix `dun-acp.queue.`; `store.ts`
  `keepQueue` writes `{queued, sent}` whenever a session's queue changes.
- Adding a context: `projects.markProject` lists the folder before the
  host answers and removes it on refusal.

## Per spec clause

### sp_1majcvb94bpfmapjv269qn (F16: chat, ask, context open at once)

| Clause | Verdict | Evidence |
|---|---|---|
| Chat opens at once, session starting in place | Delivered (code + test) | `store.ts` `startSession`; `desk/src/instant.test.tsx` "shows its chat, starting, with the composer, before session/new answers" (asserts `session/new` held, device id in `_meta.dun.id`, composer enabled). |
| Ask opens at once | Delivered by the same path, no ask-specific test | There is no separate ask entry point on base: the Asks view was removed (phase g, `docs/notes/desk-asks.md` line 344), `desk/src/asks/data.ts` has no `startAsk`. New sessions come from `FolderPicker.tsx:239`, `Switcher.tsx:295`, `ProjectsView.tsx:263`, all calling `startSession`. |
| Context opens at once | Delivered (code + test) | `instant.test.tsx` "lists the folder at once, before the host answers; a refusal takes it out again". |
| A session still starting shows that in place | Delivered (code + test) | `starting` state in `startSession`; the chat shows "What you send now waits and goes once it is ready." until `session/new` answers. |

### sp_1majcvb9496w43vx9gd6w1 (F16: early message queued, editable, removable, sent once ready)

| Clause | Verdict | Evidence |
|---|---|---|
| Shows as queued while starting | Delivered (code + test) | `instant.test.tsx` "holds what is typed, keeps it on the device, and sends it once when the session is ready": `queued` in state, row "waits for the agent", no `session/prompt` before ready. |
| Editable before sent | Delivered (code + test) | `desk/src/tiles/SessionTile.tsx` qrows `edit` unqueues into the composer; test "can be taken back into the composer before it is sent". |
| Removable before sent | Code present, no dedicated test | `SessionTile.tsx` qrows `remove` calls `store.unqueue` when `q.state === "queued"` (lines 833-843). No `instant.test.tsx` case removes a queued row without editing it. |
| Sent once the session is ready | Delivered (code + test) | `beginStart` calls `drain`; the same test asserts exactly one `session/prompt` after the answer. |
| Survives a reload | Delivered for queued; heuristic for sent | Queued: test asserts `readKept(key).queued` after `send`. Sent: reload test asserts a held message is sent and a log-shown one is not. But see the acknowledgement gap. |

### sp_1majctne1176j165fzpdd6 (F1: context added, ask made in it opens to its main chat)

| Clause | Verdict | Evidence |
|---|---|---|
| Context listed in the menu | Delivered (code + test) | Same `markProject` test as above. |
| Ask opens to its main chat in that context | Proof missing | No test composes fresh install + add folder + ask into the main chat. The path exists (`FolderPicker` -> `startSession`), but the spec-level sequence is unproven. `ux/goals/fresh-start.md` covers it in prose only; its script is the retired "old" view. |

## Acknowledgement gap

The plan's wording is "kept until the host acknowledges each message".
Base does not implement a host acknowledgement:

- `store.ts` line 197: prompts stay in `sent` "until their turn answers".
  `instant.test.tsx` asserts `readKept` keeps a sent message until the
  `session/prompt` promise resolves, then clears it. A turn answer is a
  proxy for acknowledgement, not a receipt from the host.
- On reload, `keptqueue.ts` `reconcile` (lines 59-64) decides delivery by
  substring match: a sent message whose text appears inside a replayed
  user item is treated as delivered. That is a heuristic, not an ack id;
  identical text in the log can suppress a resend, and a delivered
  message whose log entry has not replayed is queued again.

So: queued (unsent) messages are kept until sent; sent messages are kept
until the turn answers, or until a replayed log happens to contain their
text. A dev subtask sized to this gap: keep `sent` until an explicit host
signal (or record the prompt's own completion as the ack and drop the
substring match), with a test that a message received by the host but
with no answer yet survives a reload exactly once.

## Passes-when

- **Blind F16/F1 at phone and desktop widths: missing.** Both goal files
  exist on base — `ux/goals/instant-open.md` and `ux/goals/fresh-start.md`
  (fixture `empty`, Checks present) — but neither declares phone/desktop
  widths, and neither script runs the current desk: both are marked
  "Script: old", and `instant-open.md` says its script was "Not yet run
  in the sandbox: written at the merge, 2026-12-23." The only timing
  evidence, `docs/notes/instant-open.md`, is desktop-only (1440x900) and
  measured at p0-instant `45a2b638`, before base and before the Asks
  view removal. No rename is needed: the feature tree's `instant.md` /
  `first-run.md` are not files on base; the goal files keep their
  existing names.
- **Early message queued / editable / removable / sent once ready:**
  unit-proven except removal (above).
- **Queued message survives a reload until acknowledged:** queued
  survives (unit test); "until acknowledged" is the gap above.

## Verification

One test-plan block ran `npx vitest run --root desk
desk/src/instant.test.tsx` at base. It failed before running any test:
`node_modules` is absent in this checkout, npx fetched unpinned
`vitest@5.1.2`, and the run died with `ERR_MODULE_NOT_FOUND` (0 tests).
That is an environment/setup failure, not a test failure. The desk unit
tests in `instant.test.tsx` are therefore present but unverified
passing at `696ee2e6a` in this session. A dev subtask that claims any
clause above must first run `cd desk && npx vitest run
src/instant.test.tsx` with the project's pinned dependencies installed,
and say so.

## Suggested follow-on subtasks (one spec each)

1. F1 end-to-end: fresh install, add folder, ask, main chat — desk test
   on the `startSession` path, plus a current-view blind run of
   `ux/goals/fresh-start.md` at phone and desktop widths.
2. F16 acknowledgement: replace turn-answer / log-substring clearing of
   `sent` with an explicit ack, test reload exactly-once for a received
   but unanswered message.
3. F16 blind proof: rewrite `ux/goals/instant-open.md` script for the
   current desk (no Asks view) and run it at phone and desktop widths.
4. Remove-path hardening: a dedicated `instant.test.tsx` case removing a
   queued row, if the acknowledgement work does not cover it.
