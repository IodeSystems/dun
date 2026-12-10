---
question: What do the five parked hand-tests need, and what surface do the scripted browser / device / terminal drivers mirror?
source: aw4 issue i_1m9cb9aj0b6ks0ej7vcgdg and plan p_1m9cc2wzt7d776k9nne8x2 (2026-12-08/10); research recorded in the subtask room, this note written 2026-12-10
---

The five hand-test subtasks parked with cause=capability ("no agent role
holds a device / signed-in browser / real terminal"). Owner direction
(2026-12-08): Chrome over CDP (not Playwright), the Android emulator over
adb, the TUI through tmux; record with vhs or asciinema where the recording
is the deliverable. This note records what each parked test needs, the
surfaces to mirror, the pins, the concrete file set, and the titles the five
subtasks must be re-pointed to. Event citations name their kind and quote
the payload; file reads are at dun main@16796d864 unless named otherwise.

## 1. What the five parked subtasks need

Quoted verbatim from each subtask's `plan.created` event (kind named per
row; fields absent on the payload are marked absent):

- **st_1m7jc2p0p4x57mej6e0q14** — title: "Install APK on a physical Android
  device and run the device test checklist". because: "The APK has never
  been installed on a phone. Carl installs the APK on a physical Android
  device, signs in, runs a turn, answers an ask, kills and reopens the app
  (resume after last seq), tests the update offer. Defects filed as separate
  issues. Needs Carl's hands (phone, token)." `satisfies` and `specs`:
  absent. Needs: the APK (built by `tools/release-android`, on base — it
  requires `ANDROID_HOME`), plus adb and an emulator/AVD. The
  physical-device/Carl's-hands framing is what the owner direction replaces
  with an AVD.
- **st_1m7jc2p57b5d74knzgj1xb** — title: "Open signed-in web screens in a
  real browser through hz and verify the e2e checklist". because: "The
  signed-in web screens were only checked headless (Playwright). A real
  browser session through hz verifies palette, slash, panel, ask, model
  picker with real rendering. Separate from the Android test: different
  surface." `satisfies` and `specs`: absent. The checklist already exists as
  `tools/e2e-web.cjs` (103 lines, Playwright): sign in with a dund token,
  open a session, "/ palette lists commands", a slash command answers and a
  panel chip runs one, an unknown command is refused locally; it drives a
  TEST dund on localhost ("Never point it at a real service: it types the
  token into the page"). "hz" is the reverse proxy in front of
  dun.iodesystems.com (`docs/multi-host.md:244`: "the https/wss URL of a
  reverse proxy in front of the listener (hz, cloudflared)"), so a real-hz
  pass needs real credentials — that is u2 (§5).
- **st_1m7jnv0phfebv69rvv1te4** — title: "Live-run poly-lsp through its
  shared daemon under real dund, recorded at 48x24". because: "Plan items
  46/48/51 have only seen a fake poly-lsp binary; the real poly-lsp-mcp
  v0.5.2 through its shared daemon under a real dund in a real terminal is
  the untested path (initialize, relayed index/setup notices, the hook
  cancelling a node_read, the /poly-lsp table, gopls stopping ~1min after
  the client leaves, doctor)." `satisfies`:
  ["sp_1m7hc91sj18kx4wt7zngrw", "sp_1m7hc90cc2fv955fnan5rf"]. Needs: a
  tmux-driven TUI at 48x24 under a real dund with the pinned poly-lsp.
- **st_1m7jnv0z901aqn134tn94y** — title: "Live-run /raglit setup against a
  real raglit v0.9.0 daemon and the no-daemon fallback". because: "Plan
  items 51/52 have only seen httptest; the real raglit daemon path (model
  pick from dun's providers, keys by api_key_file under $DUN_HOME/keys at
  0600, PUT /api/settings/models) and the no-daemon ~/.raglit/config.json
  fallback are untested, as are the two known gaps (403 on an auth-on
  daemon, stale /raglit table after a save)." `satisfies`:
  ["sp_1m7hc93283emz905fgj4zr"]. Needs: a real raglit daemon, the tmux TUI,
  and key files (real model keys are u2).
- **st_1m7r5636m4ap5mxjwj3s57** — title: "Hand-test settle on a real model:
  walk away after a task, check report timing and waiting-on line".
  because, `satisfies`, `specs`: absent on its `plan.created` payload. Its
  checklist is F14's specs, quoted from the feature ledger (kind
  `feature.amended`, aggregate f_1m7tja62zd5h0t9wgrptkh):
  sp_1m7tja63y603s3hqsa8yj0 "Given an armed delayed settle with a settle
  delay of 2 minutes / When 2 minutes elapse with no user presence / Then
  dun reports the settle summary after the delay"; sp_1m7tja63y38445kvz9vzk2
  "Given an armed delayed settle counting down its delay / When the user
  presses a key / Then the settle delay restarts from the beginning";
  sp_1m7tja63y8ms6ws3mr9rpq "Given a settle report rendered in the TUI /
  When it shows what the session is waiting on / Then the report names the
  waiting-on state in plain terms the user can act on". Needs: a tmux TUI,
  a short settle delay, a REAL model (u2), and vhs/asciinema where the
  recording is the deliverable.

## 2. Pinned versions

`release/deps.json` at base (schema 1) pins poly-lsp-mcp **v0.5.5** and
raglit **v0.11.1**, each with four platform files (darwin/linux ×
amd64/arm64) carrying url/sha256/size. Corrections: the issue text's v0.5.4
/ v0.9.0 are stale; the plan's own text said "raglit v0.11.0" — also wrong;
the subtask's because says poly-lsp v0.5.2 — stale. `tools/pinned-tools.sh`
is the existing downloader for these pins (cache under
`${XDG_CACHE_HOME:-~/.cache}/dun/pinned`, sha256-checked, exports
DUN_POLY_LSP_MCP / DUN_RAGLIT and PATH; `make test-pinned` runs it).

## 3. The CDP surface to mirror

mcpshell main@d9c1e88, `toolkit/browser.go`, 332 lines — the
owner-designated reference, readable but not changeable from dun. Verified
against the current file (researcher read, full file at that commit):

- Lazy launch: the browser starts on the first command ("launched lazily on
  the first command and torn down by Close"), via `chromedp.NewExecAllocator`
  with `DefaultExecAllocatorOptions` plus `chromedp.NoSandbox` and
  `disable-dev-shm-usage`; `VisibleWindow` is appended when not headless.
- The browser hangs off a persistent context (`chromedp.NewContext(allocCtx)`),
  NOT a per-command child, so "canceling a command's deadline cannot tear
  the browser down"; every command runs under its own 10 s timeout
  (`browserTimeout`) as a child of that context.
- Eleven operations: open (Navigate+Location+Title), click (`Click`), type
  (`SetValue`), text (`Text`, default selector "body"), html (**InnerHTML**
  when a selector is given; `OuterHTML("html")` only for the whole page
  without one), select (**a CSS multi-query via `Evaluate`** returning
  [{text, html, tag, attrs}], not a form-`<select>` op), wait (visible /
  hidden / attached / detached → WaitVisible / WaitNotVisible / WaitReady /
  WaitNotPresent), screenshot (`CaptureScreenshot`; `FullScreenshot(100)` →
  PNG), eval (`Evaluate[any]`, i.e. Runtime.evaluate), url (`Location`),
  title (`Title`).
- `Close()` cancels in reverse order (browser context before allocator) and
  nils the context so a relaunch is possible.
- dun's go.mod has no chromedp (base grep): the browser driver adds it as a
  dependency.

## 4. The terminal and device surfaces

- **tmux is the named mechanism.** D10's TUI spec
  (sp_1m9ccm3hj2mmv546gjktns) reads: "Then the suite drives the TUI over
  tmux / And the driving sends keys with send-keys / And it reads the pane
  with capture-pane / And it waits on a timer between steps."
- **In-repo precedents for the action vocabulary.** `bin/ux` drives
  `tools/ttyrec` from `ux/walks/<name>.json`: steps `{id, promise,
  settle_ms, actions: [{type|key|wait_for|say, timeout_ms}]}`, per-size
  runs, hermetic scratch HOME, stub LLM, `env -i`. `tools/ttydrive/` (a
  nested Go module, not part of dun's build) drives a Bubble Tea UI in a
  pty with directives `send / type / key / wait / waitfor / resize / dump`.
  The tmux driver should mirror this vocabulary (a waitfor-style poll over
  capture-pane, a settle timer), but over tmux, because the spec names the
  mechanism. tmux is already used in-repo for measurement: /repaint compares
  expected vs actual via `tmux capture-pane` (`docs/ui-decisions.md:199`).
- **Measurement trap to carry in:** `docs/ui-decisions.md:173-199` —
  capture a pane from a trusted directory or the probe stops at the trust
  prompt.
- **Device:** the issue text measured adb, emulator, chromium,
  google-chrome, vhs, asciinema absent on host; tmux present.
- **Skip-with-name keeps `go test ./...` green.** D10's skip spec
  (sp_1m9ccm3hj8q5h7xraw3h9h): "Given a host missing one of the driving
  tools / When the suite runs / Then each check that needs it skips with
  the missing tool named / And the suite stays green."

## 5. u1 and u2, verbatim

The labels exist only in the plan body (`plan.written`, seq 4635390,
section "Unknowns on the issue (they widen the estimate)"):

- u1: "can the sandbox give an Android emulator /dev/kvm (nested
  virtualization), or does the device checklist need another execution
  surface?"
- u2: "what identity do the signed-in passes run against (real credentials
  vs seeded test user; real model keys vs stub endpoint)?"

On the issue they were added as two `issue.unknown_added` events (kind
named; seqs 4529690 and 4529693), carrying no u1/u2 id: the first asks
"Can the aw4 sandbox dev-toolchain image give an Android emulator access to
/dev/kvm (nested virtualization), or must the device checklist run on a
different execution surface (physical device held by Carl, or a cloud
emulator)?"; the second asks "What identity do the signed-in passes run
against: real operator credentials for dun.iodesystems.com, or a local
dund with a seeded test user? Same question for the model credentials the
raglit and delayed-settle checklists need (real keys vs a stub/fake
OpenAI-compatible server)?"

Neither blocks the driver code: the device driver probes /dev/kvm and
adb/emulator presence and skips with the name absent (§4), so u1 gates only
the actual run. u2 gates the real-hz web pass and the real-model settle
pass; against a scratch dund with a seeded token (what tools/e2e-web.cjs
already does) the driver work is runnable now.

## 6. The concrete file set

The plan leaves the file set to this research ("Research also answers u1
and u2 below and decides the concrete file set for the declaration and
drivers — dun's plan gate only admits subtask `files` that exist on base").
The plan names no paths of its own. The design, mirroring what is already
on base:

- **Declaration / prepare:** `tools/prepare-handtests.sh`, modelled on
  `tools/pinned-tools.sh` (the one idempotent fetcher already in the repo:
  cache dir, sha256 check, fails loudly naming what is missing). One
  command fetches pinned chrome-for-testing, Android cmdline-tools + an AVD,
  and vhs/asciinema; idempotent; offline from local stores where the tool
  allows (D9 spec sp_1m88f03km5crb35fbj3zd2). Hook it beside the existing
  `doctor` target in the Makefile ("checks the toolchain each target needs,
  running every tool"). This delivers D9's declaration specs for the
  hand-test tool class.
- **Shared skip harness + drivers:** a new Go package, e.g.
  `internal/handtest/`, with the skip-with-name probe (sp_1m9ccm3hj8q5h7xraw3h9h)
  and the three drivers: browser (chromedp, mirroring §3), device (adb +
  emulator), tui (tmux send-keys / capture-pane / timed waits, vocabulary
  per §4). Checklists live beside the drivers, as tests, so the five
  hand-tests become runnable checks rather than prose.

Because the plan gate only admits subtask `files` that exist on base, the
declaration, harness and driver skeletons must land (through their own
subtask) BEFORE the five hand-test subtasks name files — the re-pointed
subtasks (§7) then name only paths already on base. The gate's exact
treatment of files a subtask itself creates was not settled from the tree;
the ordering above does not depend on it.

## 7. The five subtasks' re-pointed titles

1. st_1m7jc2p0p4x57mej6e0q14 → "Drive the Android emulator (AVD) over adb:
   install the tools/release-android APK, run the device checklist" (a
   physical-device pass stays a human task if wanted).
2. st_1m7jc2p57b5d74knzgj1xb → "Run the web e2e checklist (tools/e2e-web.cjs
   steps) in Chrome over CDP against a scratch dund; the real-hz pass waits
   on u2 credentials."
3. st_1m7jnv0phfebv69rvv1te4 → same, poly-lsp-mcp **v0.5.5** (not v0.5.2 as
   its because says), tmux-driven TUI at 48x24 under real dund.
4. st_1m7jnv0z901aqn134tn94y → same, raglit **v0.11.1** (not v0.9.0 as its
   title says) daemon + no-daemon fallback.
5. st_1m7r5636m4ap5mxjwj3s57 → same, tmux-driven with a short settle delay;
   the real-model part is blocked on u2; record via vhs/asciinema where the
   recording is the deliverable.

Each is then attempted by a role holding the matching tool; un-parking is
dispatch/PM action, not part of the driver plan.

## 8. The former blocker is gone

RFX x_1m9cc4v4cc5cmytrpsnhg7 (read via rfx.read, Decided): "Answer: 1. New
D-series rung (D10 Hand-testable) with four specs: CDP browser checklist,
adb device checklist, tmux TUI checklist, skip-with-name when a tool is
absent". The rung is on the ledger: f_1m9ccm3g89khz66qy1cr58 D10
Hand-testable with sp_1m9ccm3hj6rnt4zg606psy (browser via CDP),
sp_1m9ccm3hj82f6jqs6zegpw (device via adb), sp_1m9ccm3hj2mmv546gjktns (TUI
via tmux), sp_1m9ccm3hj8q5h7xraw3h9h (skip-with-name). The driver subtasks
can name these specs now.