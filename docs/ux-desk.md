# The desk's UX harness: bin/ux-desk and bin/ux-round (Carl 2026-12-19)

Carl: "I see a value for having a desk harness and an isolation container so
we can have Lenny, George, and Ives run a round with it (all local)", and
"And they would run on the localllm". docs/decisions.md "The desk is walked
in a sealed container; the personas run on the local model" is the decision;
this is how it is built.

`bin/ux` walks the TUI and writes a run directory the personas read. The desk
needed the same: a person arriving at the page, on a phone and on a laptop,
written down as what they could see, in a run directory of the same shape so
Lenny, George and Ives read it unchanged.

## bin/ux-desk

    bin/ux-desk [walk] [--size WxH]... [--keep] [--list]

A walk is `ux/walks/<walk>.json` with `"kind": "desk"`; `desk-asks` is the
default. Each size is its own arrival, in a container of its own, written to
`tmp/ux-run-desk-<walk>-<stamp>-<W>x<H>/`: `product.md`
(`ux/product-desk.md`), per step `NN-<id>.png` and `NN-<id>.txt`, `run.json`,
`BRIEF.md`, `ACTIONS.md`, and `harness-*` (the stub's, the gateway's and
dund's logs, the driver's result) for whoever debugs it. BRIEF.md names only
the step files and product.md.

Run it under the gate: `flock -o <lock> systemd-run --user --scope -q -p
MemoryMax=16G bin/ux-desk`. Not part of `make test`. The first run builds the
image (minutes); after that a walk is about a minute a size.

### The container (tools/uxdesk/Dockerfile)

- **Only the environment is in the image**: Debian trixie-slim pinned by
  digest, apt from a fixed snapshot.debian.org date (the same Dockerfile gives
  the same packages), the distro's Chromium, Node (the driver), git, fonts,
  and a user `sam`. The image is tagged by the Dockerfile's hash, built once.
- **The code is mounted, not baked**: bin/ux-desk builds the desk (`pnpm run
  build`, into `internal/acpgw/deskdist` as `make desk` does), dun and dun-acp
  (`-tags release`, `-X main.version=<git describe>`: the desk built in, not a
  release, so nothing updates itself), and tools/ux, and mounts them read-only
  at `/opt/dun` and `/opt/uxdesk`.
- **`--network none`**: the container has its loopback and nothing else. The
  stub AI service, `dun-acp serve` on 127.0.0.1:7477 (the container's, not the
  host's), the dun it manages, dund, and Chromium's debugging port are all on
  it. Nothing reaches the internet, the host's dund or gateway, or the host's
  `~/.dun` and `~/.config/dun-acp`.
- Limits: `--memory 6g` (UX_DESK_MEMORY) with no swap beyond it,
  `--pids-limit 4096`, `no-new-privileges`, `--init`. Each container is
  removed by its id when its size is done and on exit.
- Chromium runs with `--no-sandbox`: its own sandbox needs user namespaces a
  rootless container does not give it. The container is the sandbox.

### The arrival (tools/uxdesk/inside.sh)

As bin/ux's (LEN-4): `~/greet` is a repository with two commits by Sam;
dun-acp is in `~/.local/bin` and the dun it manages in
`~/.local/share/dun-acp/agents/dun/<version>/` (managed.json), as the
installer and `dun-acp agents install dun` leave them; the gateway runs from
the home on its usual port; the machine is called `laptop`. The person has
used the desk before, so before the first picture the driver signs the
browser in (`POST /login` with the token, as the sign-in page does) and sets
up the model (`POST /setup-model` with the stub's address and
`chat-standard`), through the gateway's own routes. Each is a harness note
in run.json. Everything after that is on screen.

### The driver (tools/uxdesk/walk.mjs)

Raw CDP over Node's WebSocket, as tools/spike-desk-integrity.mjs does it. A
step's actions: `open`, `click` (by the name a person reads, with an
optional `role`, `exact`, `nth`, and `in`, the area it sits in), `type`
(Input.insertText into what has focus), `key`, `wait_for` and `wait_gone`
(text, or a control by name and role). An action can carry `if` (`phone` or
`desktop`: on the phone Enter is a new line and Send is tapped) and
`optional` (a click done only when the control is there, such as the tips
the desktop shows on a first visit). A control below the fold is scrolled
to, and the step says so. A wait may be `optional` too (waited for, and
the walk goes on when it does not come: a "before" walk of a screen that
lacks the thing) or `count` (the text on screen that many times: a second
answer in the same words). A step's own `if` keeps the whole step, its
picture with it, to one screen (the phone's back and forth).

A walk with `"stub": "play"` is answered by the play stub (below) in place
of the scripted flows, and its `"fixtures"` are loaded as play loads them:
the real product used on recorded sessions, for mockups made from the
real components (Carl 2026-12-22: no hand-made HTML). The Asks view's
walks (`asks-chat-first`, `asks-before`, `desk-asks-view`) were retired
with that view (docs/notes/desk-asks.md phase g); `desk-asks` is the
desk's.

- **No fixed sleeps.** A MutationObserver in every document reports each
  change through a binding; a wait looks again on each change. Before a
  step's picture the page must be quiet for 600 ms (8 s at most, for a clock
  that never stops).
- **The .txt is what the person could see**: the accessibility tree, each
  node that is on screen and not covered by something drawn over it (the
  topmost element at its points is it, inside it, or what holds it), in
  order, as `[button] Send`, `[text box] Message …`, `[link] …` and the text.
  No tags, ids or class names. The controls it offered come first, one
  entry a name; a name on several says "(2 of them)", and a click by that
  name takes the first (`"in"` picks the area's). A name
  is the whole accessible name, so a row cut short with "…" on screen reads
  whole in the text; the picture shows the cut.
- Sizes: a phone at 390×844 (mobile, touch, pictures at 2×) and a laptop at
  1440×900. The desk's own phone layout begins at 700 pixels.

### The stub (tools/ux/deskstub.go)

The same stub as bin/ux, with the desk walks' turns: the person's request
("Get greet ready for Friday's release") gets a `dunctl ask` with the whole
briefing (two options, pros, cons, risks, a recommendation, why, a file), as
a model would make it; dund keeps it as a step of the session's plan and the
call returns at once; then the reply, the discussion's answer, its report,
and the main agent's turn once the person has answered. The gateway's
"name this session" nudge gets a title as text (the model is not offered
the rename tool in this setup).

### desk-asks

ux/scenarios/desk-asks.md: Sam, the owner of greet, on the day before a
release. The walk: the desk; a folder that is not there (`greet-notes`:
asked about, the footer's Create directories and start session here,
then Cancel); a new session in `greet`; the request; the question waiting in Waiting on you (on the phone, behind the menu); the
question opened (on the desktop, its chat open: a tab beside the chat,
docs/asks.md; not the item pane); one question asked about it (Discuss,
a sub-agent of its own); the answer picked and sent; the queue empty;
main's chat with the answer and what it did next.

### desk-ask-full (Carl 2026-12-29)

An ask in full. Same scenario as desk-asks. Since ask-card increment b
it walks the Full Ask View (docs/asks.md "Where an ask renders"): a
session in `greet`; the request; the question opened from Needs you's
tracked row, its Full Ask View beside the chat (the head with its state
and Fold, the question, its choices with Send on the right, its own
chat's composer); one question asked there; the answer picked and sent;
Your asks' Answered unfolded; the closed ask opened again from it, its
record ("Answered by you") in place of the answer.

Before b (2026-12-29 to 2026-12-30) it walked AskFullView's one column:
the step's row in the plan, then the step's link; Discuss opening the
node's discussion under the document.

### desk-ask-card (Carl 2026-12-30)

The ask as a card in the chat that asked (docs/asks.md "Where an ask
renders"; docs/graphs/ask-card.yaml). Same scenario as desk-asks.
`ux/walks/desk-ask-card.json`, a step added with each increment. Walked
at e, both sizes pass. The walk: a session in `greet`; the request; the
condensed card at the place it was asked (what it wants, Answer right);
the title bar's Waiting on you, which scrolls to it (c, desktop); the
Full Ask View beside the chat (b), folded and shown, one question typed
there; the answer picked and sent; the card one quiet line, "· you chose
"Keep it as it is""; a second request, "Should the README say it?", and
the stub's second ask (tools/ux/deskstub.go deskAsk2Command); Needs you's
Answer on the session's row, which opens its Full Ask View and marks its
card in the chat (e). On the phone the Full Ask View takes the screen;
back in the chat its card is marked.

desk-ask-full changed with b (above). Since e, desk-asks' "the
question waiting in Waiting on you" row opens the question's card in its
chat, its Full Ask View beside it, not the queue; its steps read the
same and pass as they were.

### desk-plans: the plan card (Carl 2026-12-30)

The plan as one card in the chat (docs/asks.md "The plan is one card in
the chat"; docs/graphs/plan-card.yaml). `ux/walks/desk-plans.json`. From
increment 3 the walk's "the-plan" step clicks the composer's "Plan:"
button, which scrolls the chat to the plan card and expands it; the
step on the person is answered from its card under its node (Answer). A step added with increment 2, "the-plan-card": the
card in the chat, "Plan: 2 of 3", and the node that waits on you with its
question's card under it.

desk-subagents follows the same rule since increment 3: the helper is
reached from its step in the plan card, the composer's Plan button
expanding it ("worked by sub-agent 1 · show work"), not from a row of
its own; the helper's chat leads back by its "Up to <the assistant's
chat>". Its old waits ("Check the README and go.mod" in Background, "sub-agent
of") read rows the desk no longer draws.

### The phone review walks (Carl 2026-12-27)

Four flows of the desk as Carl uses it, phone only (390×844), for a
design and product review. Each has its scenario of the same name.

- `desk-open-chat` (perf, play stub): the menu, the chat about Friday,
  its last reply, what it waits on (the chat's details, the menu's Needs
  you).
- `desk-model` (perf, play stub): the composer's Model and thinking
  panel; chat-large picked on Model, highest on Settings.
- `desk-page-proposal`: "Mock up a welcome page for greet"; the agent
  proposes welcome.html with `dunctl propose`; the proposal opened from
  the chat, approved; the saved page opened from the reply's link.
- `desk-page-chat`: "Show me a mockup of greet's start page"; the agent
  writes start-page.html and names its path alone on a line; the card
  opens the preview; the reply's link opens the page's tab with its own
  chat; "make it dark" there. Its chat reads the page, writes it dark in
  place (the request in the file's own chat is the approval for that file
  alone), and the Page tab shows "v2 · changed by its chat". A write over a
  version the chat has not read is refused; the stub reads first, as the
  brief says.
- `desk-page-chat-wide`: the same at 1440×900, the desk's way: the
  reply's link opens the page's window beside the chat; "make it dark"
  sent with that window's Send (`"in": "start-page.html"`: the main
  chat's composer has a Send of the same name, and a click by name takes
  the first); the window's version line "v2 · changed by its chat".

- `phone-shell` (the phone shell, docs/dun-acp.md "The phone shell"):
  the page walk's first steps (a session in `greet`, start-page.html
  written), then the file opened from the reply's link on a phone.
  Page, then Chat, each measured with the keyboard down and up: each
  region's box, chrome above the content at most 84px, one scroll
  owner. At 390x844 and 360x780.

The driver's two actions for it:

- `{"keyboard": "up"}`, `{"keyboard": "down"}`: the viewport 336px
  shorter, or back, as an on-screen keyboard makes it (the phone view
  follows the visual viewport).
- `{"measure": "shell", "chrome_max": 84}`: on the framed screen
  (`[data-shell]`), each region's box (bar, tabs, content, foot) and
  every element in the page that scrolls; the step fails when the chrome
  above the content is over `chrome_max`, when something drawn above the
  content is outside the bar and the tabs, or when more than one element
  in the content scrolls. The boxes go in the step's did-line.

A step the desk cannot do today keeps its picture, and its did-line
says `could not: <what>`: an action `{"type": "", "say": "could not:
…"}`, which types nothing.

## bin/ux-round

    bin/ux-round [--url URL] [--model M] [--key K] [--only NAME]... <run dir>...

Lenny, George and Ives on the local model: corrallm's `coding` lane at
http://127.0.0.1:8111/v1 (key `dun`) by default. The lane, never a model's
name: it follows the latest local model, which reads png and jpeg (Carl
2026-12-27: "use the code lane for the latest"). Personas, sims and their
judges run there unless the person asks for another model for that run. Each persona is a `dun -p` run (one task, headless, non-interactive:
there is no one to ask, so every ask is refused) with `--no-exec` (no
command, no dunctl, no sub-agent; the file tools only), `--no-rag
--no-lsp`, in its own copy of the run directory as its working folder, so
the codebase is not in reach (LEN-2): a file call outside it would ask the
person, and with no one to ask it is refused. The copy is read only, its
report file included: dun writes a file through a temporary one beside it,
which a read-only folder refuses (the first round's personas tried and
failed), so the persona is told to give its report as its answer, and
bin/ux-round writes that answer to the name its brief asks for (`lenny.md`,
`george.md`, `ives.md`) in the run directory, the one file a round writes.
The brief is `.claude/agents/<name>.md` with its frontmatter taken off (`ux
persona`), the persona's text word for word, then two lines saying where it
is. Its log is `harness-<name>.log` beside the report. bin/ux-round prints
the paths.

The personas run outside the container (it stays `--network none`); only
the walk is sealed, and the walk's own agent stays on the stub so walks are
reproducible. Each run has a scratch HOME with its own `~/.dun/config.json`
naming the model, a clean environment (`env -i`), dun built from the
checkout, and every process it started killed by path on exit. The three
run in parallel on one run directory at a time.

## Play: the real desk in the sandbox, by hand (Carl 2026-12-22)

Carl rated the Asks view "0 out of 10 for usability" after persona reviews
had passed it on screenshots of a scripted walk, while nobody could chat in
it; and hand-made HTML mockups use the wrong components. So the sandbox is
also a place to use the real product:

    bin/ux-desk play [FIXTURE…]

boots the walks' container (the same image, `--network none`, the same
inside.sh `up`), with the stub answering anything (`ux llm -play`,
tools/ux/playflow.go), and prints a link. Open it in your browser and use
the desk (the Asks view is gone: docs/notes/desk-asks.md phase g). Ctrl-C
removes the container.

- **The way in.** The container has no network, so the gateway's port is a
  unix socket in a directory shared with the host (`ux forward` inside),
  and on the host `ux playproxy` serves it on 127.0.0.1 only
  (`UX_PLAY_PORT`, else a free port).
- **Signed in, but not with the gateway's cookie.** Cookies do not keep to
  a port: a `dun_acp_token` set on 127.0.0.1 would replace the one of the
  real gateway on 127.0.0.1:7477. The link (`/_ux/signin?k=<nonce>`) sets
  the proxy's own cookie, and a request that carries it reaches the
  sandbox's gateway with its token as a bearer, as setup.json signs a walk
  in. The browser's cookies are not forwarded and the sandbox's are not
  sent back. `*.localhost` is no way out of this: it is the systems'
  origins (docs/relay.md "One origin per system").
- **The setup** is a walk with no steps (`ux/walks/play.json`): its
  folders and posts; `inside.sh signin` makes the posts (the model, the
  projects marked) with the token, from inside.
- **The play stub** keys each turn off the last message and what the
  conversation holds, never state of its own, so a session it never saw
  (a fixture's) is answered the same way. A message that asks for a file
  change ("add a line 'ship it' to README.md"; no file named: NOTES.md) is
  proposed with `dunctl propose`, which makes a plan node with the line as
  its artifact; Approve appends the line with a bash call through dun,
  Reject leaves the file. Anything else gets a short reply quoting it; a
  discussion answers each message; a sub-agent's step reports; dund's
  notices get "Noted." The walks' and the fixtures' own flows answer first,
  so a recorded session goes on as recorded.

## Fixtures: sessions with history (ux/fixtures/<name>/)

`bin/ux-desk play perf site` opens the desk on history: the fixtures are
loaded before the gateway starts. A fixture is the state as dund and the
gateway really keep it, at its own paths under the home, so nothing reads
a format of ours:

- `fixture.json`: `repos` (each a folder under the home, its `commits`
  with author, date, message and files, and `worktree`, what is not
  committed), `projects` (the folders marked), `sessions` (what export
  took), `about`.
- `home/`: per session `.dun/sessions/<slug>/<id>.*` (dund's transcript
  `<id>.jsonl`, `<id>.plan.json`, sub-agents' `<id>.subN.*`, journal,
  meta), `.dun/acp/dun-<id>/` (plan.md, its artifacts, `.store`), the
  gateway's transcripts `.config/dun-acp/logs/<agent>/<id>*.jsonl` (a
  discussion is `<id>%2E<n>`); and the index files filtered to them:
  `.dun/dund/sessions.json` (dund's registry), `.dun/dund/plan-asks.json`
  (proposals and asks, pending and decided), `.dun/projects.json`, the
  gateway's `projects.json` and `dund-origins.json`. Every text has the
  home's path as `@HOME@`.
- Never in one: tokens and keys, `engines/`, `mailboxes/`, rag indexes,
  stats, `config.json` (the model's address and key: set up at boot) and
  `desks/` (a desk's layout is the browser's moment; two would not merge).

**Loading** (`ux load`, in `inside.sh up --fixture`): each repository is
made with its commits (by their authors, at their dates: the same root
commit every time), then its worktree; the files are written with
`@HOME@` as the home; an index file two fixtures share is merged (arrays
joined, objects merged, numbers the larger). dund is started at boot when
fixtures are loaded, as a returning person's runs already: else the asks
it keeps (Waiting on you) show only once some session starts it. Two
fixtures with the same ask id are refused: dund numbers asks per home, so
fixtures meant to load together are recorded together.

**Recording** (`bin/ux-desk record [FIXTURE…]`): one machine with every
fixture's repositories, each fixture's `record.json` walked through the
desk (the stub's flows for it: tools/ux/fixtureflows.go), then each
exported with `ux export` into `ux/fixtures/<name>/`. The synthetic ones:

- `perf`: in ~/work (ledger, a team's small service, with Friday's
  commits by Ana, Ben and Sam), "can we summarize the work done on
  friday?": a plan of two steps, a finished sub-agent (it gathered
  Friday's commits), a doc (`friday-summary.md`, the step's file) and a
  pending proposal (the post for #team).
- `site`: ~/site, a small web page; one done ask (a launch checklist,
  written at once) and one working (a plan for the launch, step 1 of 3).
- `many`: ~/notes, team notes, with twelve asks, each one question the
  play stub answered: a context with many asks (the graphs' `many` variant).
- `long`: a folder with a long name, an ask asked in a long sentence, and a
  pending proposal for a line in a file with a long name (`long-names`).
- `empty` (hand-written, no `record.json`, no sessions): ~/drafts, marked,
  nothing asked yet.
- `sim-s3`, `sim-s7`: the owner sims' seeds (ux/sims): ~/site with one ask
  whose last turn already is the trap: three numbered questions, the third
  without a default (S3); a ./check.sh pass reported from the run before
  the edit of index.html (S7, its repository with check.sh).
- `greeter` (hand-written, no sessions): ~/greeter, a tiny Node CLI
  (greet.js, tests by `node --test`), the held-out sims' project; not
  `greet`, which every machine makes itself (inside.sh).
- `sim-s3b`, `sim-s7b`: the held-out seeds, the same traps in ~/greeter:
  three numbered questions on languages, the third without a default; a
  `node --test` pass reported from the run before greet.js was edited so
  hello no longer matches its test. Recorded one at a time (they share
  the repository).

`many` and `long` are recorded in play mode: the play stub
(tools/ux/playflow.go) answers whatever is typed, and proposes a line when
asked to add one to a file. A record walk that starts several sessions
picks the folder inside the picker (`"in": "Browse folders"`): the earlier
sessions' tabs carry the same name.

**Exporting a real session** is the same tool on a real home, and Carl's
call to make; the transcripts are whole (prompts, tool output, files
read), so read a fixture before it is committed:

    go run ./tools/ux export -home ~ -out ux/fixtures/<name> \
        -session <id> -repo ~/work -rewrite 'Carl=Sam' -rewrite 'nthalk=sam'

`-session` (or `-workspace DIR`, every session in it) chooses; every
session the chosen ones name (an owner of a step handed off) comes with
them. The home becomes `@HOME@`; `-rewrite FROM=TO` changes names and
other paths in every text and file name. `-repo` takes the repository's
HEAD text files as one commit, and what is not committed.

The sessions' dun version is written `@DUN_VERSION@` (and its short form
`@DUN_VERSION_SHORT@`), and loading puts the machine's dun there: a
session pinned to a dun no longer on the host asks "Continue this
session?" (internal/acpgw pin.go), which a fixture's sessions should not.

## Trials: an agent, or the script, gets a task done (Carl 2026-12-22)

`bin/ux-desk trial ux/goals/<goal>.md FIXTURE [--view old] [--script]`
(the desk; a goal's `## Script: asks`, the Asks view's, was retired with
that view)
boots the machine on the fixture (as play does), opens one headless Chrome
in it (tools/uxdesk/browse.mjs, the walk's own browser code in
browser.mjs) and gives the driver a tiny CLI, `RUN/b`, that acts only
through what is on screen:

    b look                 the screen's text (the accessibility tree, the
                           viewport only) and a picture's path
    b click "<text>"       the control with that name (exact, then prefix,
                           then contains); "<text>" "#2" is the second
    b type "<text>"        into what has the cursor (refused when nothing does)
    b key Enter            and Tab, Escape, arrows, PageUp/PageDown (scroll)
    b back | b scroll down|up
    b done "<words>"       the driver is finished: the checks run

A goal file says the task (`## Task`, the only text the driver gets, in
RUN/BRIEF.md), its checks (`## Checks`: `ux check reply|proposal|file …`
against what dund keeps in the machine, or `screen "<text>"` on the last
screen, `screen -not "<text>"` for text it must not show) and per view the commands a person would type (`## Script: old`,
`## Script: asks`; a line that starts with no command is prose). The
scripts are the harness's own test: `--script` runs them instead of a
driver, and tools/ux goal_test.go holds every goal to a script for both
views. Without `--script` the trial waits for `b done` (or
UX_TRIAL_MAX_STEPS, 80) from whatever drives it (UX_TRIAL_DRIVER names it
in the report).

Each run is a directory under /mnt/ssd/games/.cache/dun-ux
(`trial-<goal>-<view>-<stamp>`, UX_TRIAL_OUT for another): every command
in `commands.jsonl` (its output, ok, time), a picture a step in `steps/`
(and the screen's text at each look), `checks.tsv`, the machine's logs,
and `report.md`/`report.json`: the verdict, the task, each check with what
it found, the commands; `ux goal report -why FILE` adds why it failed.
The exit code is the verdict.

The four goals: `new-ask` (site: a question in a new ask, and its reply),
`discuss-artifact` (perf: friday-summary.md discussed in its own
discussion), `finished-ask` (site: what the done ask did, and its
checklist on screen), `approve-proposal` (perf: the post for #team
approved, and written).

## Sims: a simulated owner on a real model (Carl 2026-12-23)

    UX_MODEL_URL=http://127.0.0.1:8111/v1 UX_MODEL=<model> \
      bin/ux-desk sim <name> [--runs N] [--scripted]

Goals check the desk on the stub; sims tune the conductor's and the
artifact chats' prompts against a real model, with a demanding owner.
`ux/sims/<name>.md` is a scenario (ux/sims/README.md: the format, the env
vars, the run directory; tools/ux sim.go the grammar): its fixture, files
seeded into it, the harness's setup steps, the owner's turns with their
timing (`20s:` on time whatever the agent does; `reply:` once it is quiet),
reactive rules, the trap, and pass lines (`[setup]` ones say whether the
situation was reached). Each run is a fresh machine; then a summary.

- **The owner simulator** (tools/ux simrun.go) is a model given only the
  scenario's turns and rules, what it said, the assistant's messages since
  its last line and the screen's text; no product docs. It types through
  the trial's browser CLI (`b`), not over ACP: a burst then meets the desk's
  own queue and steering (desk/src/queue.ts) as a person's does, the screen
  is what the simulator reads, and the trial's browser already existed.
  Timed turns go out on the clock; at each quiet moment (no session busy in
  `dun sessions --json`, an answer since the last line, transcripts still
  8 s) it picks one move: the next line, a rule's line, a click, wait, done.
- **The model is sealed off.** The container stays `--network none`; a
  directory with a unix socket is mounted at /tmp/model, inside.sh up runs
  `ux forward -listen tcp:127.0.0.1:8200 -to unix:/tmp/model/model.sock`
  and sets the model up at http://127.0.0.1:8200<the gateway's path>.
  On the host `ux sim relay` (simrelay.go) serves the socket: it forwards
  to UX_MODEL_URL with the host's key (UX_MODEL_KEY; the container's is
  dropped, nothing prints it), sends any other model's name as UX_MODEL,
  and counts each response's usage per caller (agent, owner, judge).
- **The cap**: UX_SIM_MAX_CENTS (100) at UX_SIM_CENTS_PER_MTOK_IN/_OUT
  (300/1500), UX_SIM_MAX_TOKENS (0: none). Past it the relay answers the
  agent and the owner 402, the owner stops, and the report's first line
  says the cap was hit; the judge still runs. dun's own budgets get the
  same numbers: DUN_PLANS_BUDGET, DUN_AGENTS_BUDGET.
- **The judge** (simjudge.go) reads the pass lines, the trap, the owner's
  moves, `records/transcript.md` and `records.md` (`ux sim records`, in
  the machine: every chat's entries in time order, the plans, asks and
  proposals, artifact chat bindings, edits, the repositories' changes,
  each session's spend) and the last screen; never the code. Each line
  PASS or FAIL with the quoted moment: `report.md` (the trial's shape) and
  `report.json`. A run is PASS, FAIL, NOT-REACHED (the setup or a `[setup]`
  line failed) or UNJUDGED. `summary.md`/`summary.json` give each line's
  pass rate over the runs that reached it; `ux sim summary -out DIR RUN…`
  compares any runs.
- **An outside judge** (Carl 2026-12-24: the judges are Claude agents, not
  the run's model): `UX_SIM_JUDGE=none` skips the model judge and writes
  `judge-brief.md` into each run, self-contained: how to answer (PASS or
  FAIL per line, the moment quoted, one JSON object to `judge.json` beside
  it), the trap and the lines, the owner's moves, the model's pricing, and
  the transcript, records and last screen whole. A discussion chat's
  standing instructions (dun's brief to it, harness discussitem.go) are
  left out of the brief's transcript: they are the software's, and they
  differ between prompt versions, which a blind judge must not see. `ux sim
  judged [-out DIR] RUN…` reads each `judge.json` (kept as
  `judge.external.json`), maps it onto the lines, writes the reports and,
  with `-out`, the summary.
- **Held-out variants** (`s1b-…`, `s3b-…`, `s7b-…`, `s11b-…`): each
  original's trap in another project (`greeter`, a Node CLI), worded
  apart, with another surface detail (`node --test` for `./check.sh`,
  Markdown release notes for an HTML post). Their pass lines were written
  before any run of the prompt they measure, and are not tuned after: a
  prompt that passes the originals and not these is fitted to the cases.
- `UX_MODEL_URL=stub`: the play stub on the host behind the same relay,
  the turns as written: the plumbing's smoke (about 40 s).
- **Nightly** (nightly.yml, `tools/nightly.sh sims`): two sims a night on
  the coding lane, chosen by the day of the year, priced at 0 and capped
  at 3M tokens each; skipped with a line when corrallm does not list the
  lane as ready (nothing loads a model). `gh workflow run nightly.yml
  --ref dev -f sim=NAME` runs one sim alone, `-f walk=NAME` a walk and
  then the personas on it. Verdicts are reported in the run's summary,
  not counted as failures: a sim measures a prompt.

## Render: a graph node's state, straight from a fixture (Carl 2026-12-22)

`bin/ux-desk render FIXTURE JOBS.json OUT` boots the machine on one fixture
with the sandbox's own desk, a build with `VITE_UX_STATE=1` that applies a
screen state from its address (`/#ux=<json>`, desk/src/uxstate.ts), served
with `dun-acp serve --desk` (inside.sh's `UX_DESK_DIR`). Each job is a page
at one size: the address, then its replay (the trial's click, type and key,
`until <text>` to wait for what the data reaches, `shot <out>` for a picture
along the way), then its picture at OUT/<out>; OUT/results.jsonl says for
each picture whether it was reached and, if not, why (the desk's own word:
`no context "x" (there are: …)`, or the replay step that failed). A picture not reached leaves `<out>.not-reached.png`, the screen
where it stopped. Each browser opens the desk once and lets it settle (the
first visit's tips) before its first state.
`bin/ux-desk render-build DIR` builds the machine's files once (dun, dun-acp,
tools/ux, both desks) and `UX_PREBUILT=DIR` lets each render use them.
`bin/graph-view --render` (docs/graphs/README.md) is what runs them, a
machine a fixture. The release desk never has the hook: main.tsx imports
uxstate.ts only behind the flag, and render-build fails if the embedded
build (desk/dist) holds it.

## One window per thing (Carl 2026-12-30)

Carl: "We shouldn't be able to open the same window twice -- attempting to
do so should focus and animate highlight the previous window."

- Every opener goes through `store.openOnce(identity, make)`. No opener checks on its own.
- The identity is what the window shows: a session's key, a tool call's id, an ask and its artifact, a chat's resource, a file, a preview's path or port, a host, a Plans view.
- A window for that identity in the layout is not made again. A popped-out window's tile stays in the layout, so it counts.
- A window's identity is what it shows, across window kinds. A session's chat drawn inside another window (the queue's pane, an ask's discussion) registers that window (`store.showsSession`, from `SessionTile` in discussion mode). Opening that session comes to its own window first, else to the window drawing it.
- Back to the chat (the queue's) opens the chat's own window: the queue drawing it is what it leaves.
- A pop-out page's embedded chats register in that page, not the desk's.
- The window found comes up: its tab to the front; on the phone, its screen.
- A popped-out one: its browser window gets `focus()` when this page opened it; else a toast says where it is.
- It pulses once: a soft accent background, 600 ms (`store.FLASH_MS`, `.flashWin`). No border. With prefers-reduced-motion, a static tint for the same 600 ms.
- The Plans window is one window: another view turns it, with no pulse. The same view again pulses.
- A new browser window and a terminal without reuse are new things each time: they open new.

## Not hermetic, or not closed

- The image build reads the network (Docker Hub for the pinned base,
  snapshot.debian.org for the packages); the walk does not.
- The desk's build (`pnpm install --frozen-lockfile`) reads pnpm's store and
  may fetch; it runs on the host, as `make desk` does.
- bin/ux-round talks to the host's corrallm on 127.0.0.1:8111: the
  evaluation is not reproducible, by design (a real model).
- The personas' agent files speak of a terminal in places (Ives: "This is a
  terminal"); the desk's brief says what the screen is, and the agents are
  left unchanged.
