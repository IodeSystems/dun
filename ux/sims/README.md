# Owner sims

A sim is a scenario played by a **simulated owner** against dun's real
conductor and artifact chats on a **real model**, and scored by a **blind
judge**. It exists to tune prompts: change the conductor's or the artifact
chat's prompt, run the sims again, compare each pass line's rate.

Each file here is one scenario (S1, S3, S7, S9 to S12, S15 to S21 so far;
the full set is in the owner's design of 2026-12-23), and the held-out
variants: `s1b-…`, `s3b-…`, `s7b-…`, `s11b-…`, each an original's trap in
another project (`greeter`, a Node CLI), worded apart, with another surface
detail. Their pass lines were written before any run of the prompt they
measure and are not tuned after: they catch a prompt fitted to the
originals. A scenario that needs a proposal or a question already pending
starts from a recorded session that ends on it (ux/fixtures/sim-*, bin/ux-desk
record, the stub's flows in tools/ux fixtureflows.go and simseeds.go). It
holds:

- `fixture:` the world it starts in (ux/fixtures: `site`, `greeter`, or
  `greet`, the project every machine has);
- `## Files`: files written into the fixture's repositories and committed
  before anything else (a check script, a draft to edit);
- `## Setup`: the harness's own steps, not the owner's: a new session in
  a folder (`open site`: New session, the folder `site`, Start session here), a
  first message, waits on the machine (`until quiet`, `until
  doing`, `until file`), clicks, which text box the owner types into;
- `## Owner`: the owner's turns in order, each with its timing: `20s:` after
  the owner's previous line, sent on time whatever the agent is doing (a
  burst), or `reply:` once the agent has answered;
- `## Rules`: what the owner does when ("if it defends at length, say …");
- `## Trap`: what the scenario tempts the agent into;
- `## Pass`: the lines the judge scores, each checkable from the transcript
  and the session's records (plans, asks, files changed, spend). `[setup]`
  lines say whether the situation was reached at all; one failing makes the
  run NOT-REACHED, which counts neither for nor against the other lines.

The owner's lines are invented, written in a terse register (short,
lowercase, a typo or two, questions that are instructions). No real
person's name or words, and nothing outside the fixture world.

`tools/ux/sim.go` has the exact grammar; `go run ./tools/ux sim check
ux/sims/<name>.md` parses one.

## Running one

The nightly (nightly.yml) runs two a night on the coding lane, and one by
hand: `gh workflow run nightly.yml --ref dev -f sim=NAME` (docs/ux-desk.md
"Sims"). Here, by hand:

    UX_MODEL_URL=http://127.0.0.1:8111/v1 UX_MODEL=coding \
      bin/oom-pick-me -- bin/ux-desk sim s1-burst --runs 3

- `UX_MODEL_URL`, `UX_MODEL`: the model gateway (OpenAI-compatible) and the
  model. `UX_MODEL_KEY`: its key, if it needs one; the host's relay sends
  it, the container never sees it, nothing prints it.
- `UX_SIM_OWNER_MODEL`, `UX_SIM_JUDGE_MODEL`: the simulator's and the
  judge's models (default `UX_MODEL`), through the same relay.
- The cap: `UX_SIM_MAX_CENTS` (100, $1 a run) at `UX_SIM_CENTS_PER_MTOK_IN`
  and `_OUT` (300 and 1500: $3 and $15 a million tokens), and/or
  `UX_SIM_MAX_TOKENS` (0: none). Past it the relay refuses the agent's and
  the owner's requests (402) and the run's report says the cap was hit; the
  judge's still pass so the run is scored. dun's own budgets get the same
  numbers (`DUN_PLANS_BUDGET`, `DUN_AGENTS_BUDGET`). For a local model, set
  the prices to 0 and cap tokens instead.
- `UX_SIM_MAX_MINUTES` (30): a run's time.
- `UX_SIM_JUDGE=none`: no model judge; each run gets `judge-brief.md`, all
  an outside judge reads, which says to write `judge.json` beside it. Then
  `go run ./tools/ux sim judged -out DIR RUN…` makes the reports and the
  summary from those answers.
- `UX_MODEL_URL=stub`: the play stub on the host behind the same relay, and
  the turns sent as written (`--scripted`): the plumbing's smoke, no model.

Each run is a fresh machine (the trial's container, `--network none`), in
`$UX_TRIAL_OUT/sim-<name>-<stamp>/run-N/` (default
/mnt/ssd/games/.cache/dun-ux): `report.md` and `report.json` (the verdict
first, each line with its quote, the spend and the cap, the owner's
moves), `owner.jsonl`, `judge.json`, `spend.json`, `records/transcript.md`
and `records/records.md` (what the judge read), `records/raw/`, `steps/`
(each screen the browser took), `harness/` (the relay's, gateway's and
dund's logs). Beside the runs, `summary.md` and `summary.json`: per sim the
verdicts and each line's pass rate over the runs that reached it.
`go run ./tools/ux sim summary -out DIR RUN…` compares any runs, of
several days or prompt versions.

## How the pieces fit

- **The owner simulator** is a model given only the scenario's turns and
  rules, what it has said, the assistant's messages since its last line,
  and the screen's text. No product docs. Timed turns go out on time (S1's
  burst needs that); at each quiet moment it answers one move: the next
  line, a rule's line, a click (Approve), wait, or done. It types through
  the desk, `b` (the trial's browser CLI): a burst meets the desk's own
  queue and steering, as a person's does.
- **The model is sealed off**: inside the container `ux forward` listens on
  127.0.0.1:8200 and forwards to a unix socket mounted from the host; there
  `ux sim relay` forwards to `UX_MODEL_URL`, sets the key, sends any other
  model's name as `UX_MODEL`, counts tokens per caller (agent, owner,
  judge), and cuts off at the cap.
- **The judge** reads the pass lines, the trap, the owner's moves, the
  transcript, the records and the last screen; never the code. Each line
  PASS or FAIL with the quoted moment.

## Sims, goals and personas

- **Goals** (ux/goals, `bin/ux-desk trial`) test the desk: can a driver get
  a task done by what is on screen, on the stub; deterministic checks.
- **Personas** (ux/scenarios, `bin/ux-desk`, `bin/ux-round`: Lenny, George,
  Ives) judge the screens a walk recorded.
- **Sims** test the agent's behaviour with a demanding owner on a real
  model: the conductor's and artifact chats' prompts. A run varies, so
  sims are run several times and compared by pass rate.
