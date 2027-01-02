# Setup-mode audit (Phase 0 step 9, base main@8c585fa08)

Audit of the two scenarios against base. No code changed.
Ran: `TestSetupModeTransitions`, `TestSetupAutoStartsDund`,
`TestSetupInstallsDunThenStartsDund`, `TestSetupModeServesUpdatesAndShells`,
`TestNoSetupModeWithoutRequire` in `./internal/acpgw/` — all pass.

## Scenario 1: no dund reachable runs in setup mode only

Proven at the gateway:

- `internal/acpgw/server.go:193-239`: `/agents`, `/setup`, `/updates`,
  `/updates/`, `/term/` are `setupRoute` (served in setup mode); every
  other host route (`/a/`, `/sessions`, `/plans*`, `/model`, `/fs/`,
  `/asks/yours`, `/host`, …) is `hostRoute`, gated by `unlessSetup`
  (`setup.go:851-864`): 503 with `X-Dun-Setup: 1`.
- `/api/` is a `setupRoute` but `setupPolicy` (`api.go:68-84`) answers
  503 per op unless marked `dun.servedInSetup`.
- `setup_test.go:inSetupMode` asserts: `/agents` has no agents and a
  `Dund` with `Say: "dund isn't running on hz"`, `Action: "setup"`;
  `/sessions`, `/model`, `/plans`, `/asks/yours`, `/host`, query `model`,
  10 other ops and both subscriptions answer 503 "setup mode"; a
  session's process is refused via `setupErr` (`agent.go:80-82`).
- Desk: `DundSetup` (`desk/src/agents/Agents.tsx:121-152`) draws one
  row, one button (`Set up` / `Restart dund` / `Try again`). Covered by
  `desk/src/agents/dundsetup.test.tsx` (one button, say text, no
  "No ACP agents here").

Not proven / gaps:

1. **Desk-wide "no chat, ask or context" is not tested.** The desk test
   renders only `NoAgents` in isolation. `EmptyDesk.tsx` still renders,
   for a setup-mode host, the closed/previous session lists and the
   waiting-asks "Answer the first" card (from the local store / `usePlans`),
   and the Open section (Files, Terminal, Browser, Hosts). Terminal and
   `/updates` are deliberately served in setup mode (`setup.go` header;
   `TestSetupModeServesUpdatesAndShells`), so they are not chat/ask/
   context — but no test shows a setup-only desk offering no chat/ask/
   context entry, and the session/ask sections are not filtered by
   `inSetup`. Needs a desk test on `EmptyDesk` (or a fix filtering
   those sections by `inSetup`).
2. **No-release edge:** when `canInstallDun()` is false,
   `setupStatusOf` sets `Action: ""` (`setup.go:355-361, 381-386`), so
   the desk offers no action at all. `TestSetupInstallsDunThenStartsDund`
   (second half) and `dundsetup.test.tsx` ("no dun and nothing to
   install it from") prove this is intended — the spec's "offers one
   action, Set up" does not hold in this case. Spec wording needs the
   exception, or the gateway needs a release path.

## Scenario 2: Set up installs and starts dund, setup mode ends by itself

Proven:

- Install-then-start: `TestSetupInstallsDunThenStartsDund` — no dun on
  host, `POST /setup` installs the managed dun from its signed release,
  starts dund, `GET /model` 200, `/agents` carries the managed dun.
  Code: `setupOnce` (`setup.go:714-756`) installs when `a == nil || tooOld`,
  then `startDund`.
- Auto-start with no click: `TestSetupAutoStartsDund` — follower starts
  dund once per down period (starts 1, then 2, then 3 after kills),
  desks pushed `starting` then up. `TestSetupNoticesDundStartedElsewhere`
  covers a dund started outside the gateway via the socket watch.
- Desk follow, unit level: `dundsetup.test.tsx` — `DundSetup` mounts
  `store.followSetup` (GET `/setup?wait=1&have=…`), Set up POSTs, a
  `wait=1` answer with `up: true` triggers `refreshHosts` + model read
  with no reload; `onSetupNote` (a `_dun/model` push with `setup`)
  patches the host into setup mode. Code: `store.ts:481-546`,
  `setupAnswer` (`setup.go:502-543`).

Gap:

3. **`_dun/model` setup push while in setup mode is unproven end to end.**
   `followSetup` is only mounted where `DundSetup` renders
   (`EmptyDesk.tsx:123`, `NoAgents` via `SideNav.tsx:690` and
   `FolderPicker.tsx:386`). The other exit path, the `_dun/model` push
   (`store.ts:905`), arrives on ACP connections — but `/a/` is 503 in
   setup mode and the GraphQL subscriptions are refused at subscribe
   (`setup_test.go` inSetupMode, "refused at subscribe"). No test proves
   a desk that is not showing `DundSetup` (e.g. another host's window)
   learns setup mode ended without a reload. Needs a live-daemon test:
   desk connected, dund down then up, assert the host leaves setup mode
   via push/follow without reload; or a fallback that re-follows when
   the last `DundSetup` unmounts.

## Feature tree

Confirmed: `sp_1ma6xvr02aw5wp5e3cpqdb` ("A host with no dund serves
every agent but dun") is not retired and neither new scenario exists as
a spec row. That is the RFX `x_1mba5gwtzf2rtvna6h4sg8`'s work, not a
code gap.

## Bottom line

Gateway behaviour for both scenarios is built and tested. Two desk
gaps remain: (1) setup-only desk rendering beyond the setup row,
(3) setup-exit push delivery when no `DundSetup` is mounted. Plus
(2) the no-release "no action" exception to "offers one action".
