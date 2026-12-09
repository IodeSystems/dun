"""dun as a Harbor installed agent, for running dun on the Harness Leaderboard's
benchmarks (huggingface.co/spaces/joelniklaus/harness-leaderboard) locally.

    harbor run --agent dun_agent:Dun -m fireworks-glm-5p3-flash -p <tasks> ...

Install uploads prebuilt static binaries (make -C examples/harbor bin) instead of
building in the trial container: dun, plus the host's CA bundle,
because many task images have no ca-certificates and dun is a static Go binary.
poly-lsp and raglit stay off, as with dun's defaults. mcpx (MCP servers from
bash, Python and Node: dunctl mcp, dun_mcp, @iodesystems/dun-mcp; docs/mcpx.md)
is built into dun and needs nothing more uploaded; the trial's DUN_HOME has no
mcp.json, so no MCP server is configured.

The model is reached through an OpenAI-compatible endpoint (DUN_URL, DUN_LLM_KEY
from the worker's environment). The reasoning effort is dun's own /effort level,
written to $DUN_HOME/effort.json and sent as reasoning_effort (DUN_REASONING=openai).

dun runs in engine mode (--engine): the JSON event log goes to /logs/agent/dun.jsonl,
and its usage event gives the token counts. cost_usd is dun's own figure when it has
one: the usage event's spend.session_cost is the sum of the costs the gateway
reported per response, children and side calls included, so a run on mixed models
is priced per response by whoever served it. When the gateway reported a cost for
only some responses, the run was killed before a usage event, or the currency is
not USD, cost_usd is priced per model from the token counts instead: the parent's
at DUN_PRICE_IN / DUN_PRICE_CACHED / DUN_PRICE_OUT (USD per 1M tokens, the price
of DUN_MODEL), each child's at its own model's entry in DUN_PRICES (a JSON object,
or a path to one: {"model-id": {"in": 1.0, "cached": 0.1, "out": 4.0}}, USD per
1M). A model with no price leaves cost_usd unset: the run's cost is unknown, never
priced at another model's rate. /logs/agent/cost.json records how it was priced.

Memory (dun's memory tool and recall of notes) is off: DUN_MEMORY=0 unless the
worker's environment sets DUN_MEMORY, e.g. DUN_MEMORY=1 for a run that wants it.
Code and docs search through dund is off the same way: DUN_CODE_SEARCH=0 unless
the worker's environment sets it. So are the user's rules files (~/AGENTS.md,
~/CLAUDE.md, ~/.claude/CLAUDE.md in the container): DUN_USER_RULES=0 unless set.
The answer-formatting prompt is off the same way: DUN_FORMAT_PROMPT=0 unless set.

A seed plan (docs/plan-format.md): with DUN_SEED_PLAN_DIR set, <dir>/<task>.md is
uploaded and dun starts with --plan on it (lean mode); a task with no file there
fails. The plan's result file is written to /logs/agent/plan.result.json, in the
trial's agent logs. DUN_CONDUCT, DUN_CONDUCT_MAX, DUN_CONDUCT_ISOLATION and
DUN_SUB_CONTEXT pass through.

Sub-agents (conductor mode) are separate sessions: after the run their transcripts
are copied to /logs/agent/children/<child-id>.jsonl (see CHILDREN below), with
children/index.json (step, child, attempt, path, tokens). The token totals reported
are the parent's last usage event plus each child's last tally.
"""

from __future__ import annotations

import json
import os
import re
import shlex
import tempfile
from pathlib import Path
from typing import override

from harbor.agents.installed.base import BaseInstalledAgent, with_prompt_template
from harbor.environments.base import BaseEnvironment
from harbor.models.agent.context import AgentContext

HERE = Path(__file__).resolve().parent
# DUN_HARBOR_BIN: the dir with dun to upload. A baseline arm (the old legacy
# mode) is a pinned old binary there, with mcpshell beside it and
# DUN_PROFILE=legacy passed through; this tree's dun is lean only and runs no
# mcpshell.
BIN = Path(os.environ.get("DUN_HARBOR_BIN", HERE / "bin"))
REMOTE = "/installed-agent/dun"
# Lean mode's PATH dir: only a dunctl link to dun (docs/lean.md). dun's own
# dir stays off the model's PATH; dun is run by absolute path.
CTL_DIR = "/installed-agent/dunctl"
HOME = "/installed-agent/dun-home"
LOG = "/logs/agent/dun.jsonl"
TASK = "/installed-agent/task.jsonl"  # the instruction, as dun's first input event
SEED_DIR = f"{REMOTE}/seed"
PLAN_RESULT = "/logs/agent/plan.result.json"
# A sub-agent (lean child) is its own session: its transcript is
# $DUN_HOME/sessions/<project>/<parent-id>.sub<N>.jsonl with a sidecar
# <parent-id>.sub<N>.agent.json beside the parent's (internal/harness/subagent.go
# childSessionFile, agentFile). It has no event log of its own: the transcript is
# the record, and each assistant entry carries that round's usage. After the run
# they are copied to /logs/agent/children/<child-id>.jsonl (child-id =
# <parent-id>.sub<N>); the index children/index.json is built host-side.
CHILDREN = "/logs/agent/children"
COPY_CHILDREN = (
    f"mkdir -p {CHILDREN}; "
    f'for f in "$DUN_HOME"/sessions/*/*.sub[0-9]*; do '
    '[ -f "$f" ] || continue; '
    'case "$f" in *.recap*) continue;; esac; '  # folded-history files, not the transcript
    f'cp "$f" {CHILDREN}/ 2>/dev/null; done; '
)
CHILD_RE = re.compile(r"^(?P<id>.+\.sub(?P<num>\d+))\.jsonl$")
# dun's own cut. Harbor's per-task agent timeout is the one that decides; this only
# keeps dun from running forever if Harbor's is unset. It must sit above every
# Harbor limit a run can set: at 3h it cut dun short of a 4x multiplier's 4h on 14
# of TB2's 89 tasks while pi, which has no cut of its own, ran on (2026-12-05,
# regex-chess). 24h is above TB2's longest 4x limit (build-pov-ray, 13h20m).
TIMEOUT = os.environ.get("DUN_HARBOR_TIMEOUT", "24h")

# How dun's exit status reaches harbor: the shell's tail after dun runs. The
# status goes on a "dun exit N" line at the end of dun.stderr (run.sh reads it),
# and any nonzero status is passed on, so harbor raises
# NonZeroAgentExitCodeError and the trial fails visibly rather than scoring a
# dun failure 0.0 like the model's. dun exits (cmd/dun/headless_exit.go): 0
# finished, its --timeout cut included (a model outcome); 3 the model endpoint
# failed (run.sh stops the run: every later trial would be noise,
# i_1m92c4scr4r71hk0ags6cg); 1 dun itself broke (a 400 for a request it built,
# an unexpected error: run.sh counts a dun error and goes on). Carl 2026-12-07.
EXIT_STATUS = "rc=$?; echo dun exit $rc >> /logs/agent/dun.stderr; exit $rc"


def old_mode(env: dict) -> bool:
    """The run asks for the removed legacy mode (a pinned old DUN_HARBOR_BIN):
    DUN_PROFILE=legacy, else DUN_LEAN 0, false, off or no. Nothing set is the
    default profile (lean), as dun reads it."""
    prof = env.get("DUN_PROFILE", "").strip().lower()
    if prof:
        return prof == "legacy"
    return env.get("DUN_LEAN", "").strip().lower() in ("0", "false", "off", "no")


def agent_deadline_sec(trial_dir: Path) -> "float | None":
    """The trial's agent timeout, less a margin, in seconds; None when unknown.

    Harbor hands the effective agent timeout only to its oracle agent, so an
    installed agent is never told it: dun ran under --timeout 24h, its deadline
    warnings never fired, and a 15-minute task was cut by harbor mid-step with
    nothing written (aw4 i_1m947a0bxegaphw0pbj789 item 2; 2026-12-07: 0 of 73
    trials saw a [deadline] note). It is resolved here as harbor's
    Trial._compute_agent_timeout_sec does: the run's override or the task's
    [agent] timeout_sec, capped at max_timeout_sec, times the multiplier, from
    the trial's config.json (beside logs_dir) and the task's task.toml. The
    margin (5%, at least 60 s) is for dun to end its last step and exit before
    harbor kills it. DUN_HARBOR_DEADLINE=off turns it off.
    """
    if os.environ.get("DUN_HARBOR_DEADLINE", "").strip().lower() in ("off", "0", "none"):
        return None
    try:
        import tomllib

        cfg = json.loads((trial_dir / "config.json").read_text())
        agent = cfg.get("agent") or {}
        base = agent.get("override_timeout_sec")
        if base is None:
            task = tomllib.loads((Path(cfg["task"]["path"]) / "task.toml").read_text())
            base = (task.get("agent") or {}).get("timeout_sec")
        if base is None:
            return None
        cap = agent.get("max_timeout_sec") or float("inf")
        mult = cfg.get("agent_timeout_multiplier")
        if mult is None:
            mult = cfg.get("timeout_multiplier") or 1.0
        total = min(float(base), cap) * float(mult)
    except (OSError, KeyError, TypeError, ValueError):
        return None
    if total <= 0:
        return None
    return max(total - max(60.0, total * 0.05), total / 2)


def usage_totals(lines) -> "tuple[int, int, int] | None":
    """(processed, cached, generated) from dun's event lines, or None.

    A usage event carries the session's RUNNING totals (cmd/dun/emit.go
    usageEvent), so the last one stands for every turn before it: they are not
    summed. A turn killed before its usage event (an agent timeout) is counted
    from the request `done` events after the last usage event: those cover the
    parent's rounds only, not children's.
    """
    processed = cached = generated = 0
    pend = [0, 0, 0]
    seen = False
    for line in lines:
        try:
            e = json.loads(line)
        except ValueError:
            continue
        t = e.get("type")
        if t == "usage":
            seen = True
            processed = int(e.get("processed") or 0)
            cached = int(e.get("cached") or 0)
            generated = int(e.get("generated") or 0)
            pend = [0, 0, 0]
        elif t == "request" and e.get("phase") == "done":
            seen = True
            c = int(e.get("cached") or 0)
            pend[0] += int(e.get("prompt") or 0) - c
            pend[1] += c
            pend[2] += int(e.get("gen") or 0)
    if not seen:
        return None
    return processed + pend[0], cached + pend[1], generated + pend[2]


def usage_spend(lines) -> "dict | None":
    """The last usage event's spend (proto.Spend: the session's summed
    gateway-reported cost over every model it used), or None."""
    spend = None
    for line in lines:
        try:
            e = json.loads(line)
        except ValueError:
            continue
        if e.get("type") == "usage":
            spend = e.get("spend")
    return spend if isinstance(spend, dict) else None


def dun_cost(spend: "dict | None") -> "float | None":
    """The session's cost in USD as dun's gateway reported it, or None when
    unknown: none reported, another currency or mixed currencies, or only
    some responses carried a cost (a partial sum is not the run's cost)."""
    if not spend or spend.get("session_cost") is None or spend.get("mixed"):
        return None
    if spend.get("currency") not in ("USD", "USD estimate"):
        return None
    if int(spend.get("costed_calls") or 0) < int(spend.get("calls") or 0):
        return None
    return float(spend["session_cost"])


def model_prices(env=None) -> "dict[str, tuple[float, float, float]]":
    """Per-model prices (USD per token) in, cached, out: DUN_PRICES (a JSON
    object or the path of one) and DUN_PRICE_* for DUN_MODEL."""
    env = os.environ if env is None else env
    out: dict = {}
    raw = env.get("DUN_PRICES") or ""
    if raw:
        try:
            tab = json.loads(raw if raw.lstrip().startswith("{") else Path(raw).read_text())
        except (OSError, ValueError):
            tab = {}
        for m, p in (tab.items() if isinstance(tab, dict) else []):
            try:
                out[m] = (float(p["in"]) / 1e6, float(p["cached"]) / 1e6, float(p["out"]) / 1e6)
            except (KeyError, TypeError, ValueError):
                pass
    legacy = [env.get(k) for k in ("DUN_PRICE_IN", "DUN_PRICE_CACHED", "DUN_PRICE_OUT")]
    if all(legacy) and env.get("DUN_MODEL"):
        out.setdefault(env["DUN_MODEL"], tuple(float(x) / 1e6 for x in legacy))  # type: ignore[arg-type]
    return out


def priced_cost(parts: "list[tuple[str, int, int, int]]", prices: dict) -> "tuple[float | None, list]":
    """(cost, detail) of (model, processed, cached, generated) parts, each at
    its own model's price. None when any part's model has no price."""
    total, detail, missing = 0.0, [], False
    for model, pr, ca, ge in parts:
        p = prices.get(model)
        cost = None if p is None else pr * p[0] + ca * p[1] + ge * p[2]
        missing = missing or cost is None
        total += cost or 0.0
        detail.append({"model": model, "in": pr, "cached": ca, "out": ge, "cost": cost})
    return (None if missing else total), detail


def _json(path: Path):
    try:
        return json.loads(path.read_text(errors="replace"))
    except (OSError, ValueError):
        return None


def transcript_usage(path: Path) -> "tuple[int, int, int, int]":
    """(processed, cached, generated, rounds) of a child's transcript.

    Entries carry PER-ROUND usage (agentkit Entry.Usage), so summing them is
    right here, unlike usage events. A fold or recap removes the rounds it
    summarized from the transcript, so this can undercount: it is the fallback
    for a child the result file does not list.
    """
    p = c = g = n = 0
    try:
        lines = path.read_text(errors="replace").splitlines()
    except OSError:
        return 0, 0, 0, 0
    for line in lines:
        try:
            u = json.loads(line).get("Usage")
        except (ValueError, AttributeError):
            continue
        if isinstance(u, dict):
            p += int(u.get("processed") or 0)
            c += int(u.get("cached") or 0)
            g += int(u.get("generated") or 0)
            n += 1
    return p, c, g, n


def children_index(logs: Path) -> list:
    """One row per copied child transcript in logs/children, by child number:
    {child_id, child, step, attempt, path, bytes, tokens {in,cached,out},
    rounds, source}. step and attempt come from plan.result.json's runs (none
    without a seed plan or if the result was never written: step is null).
    tokens are the result's run for that child (its last tally) when listed,
    else summed from the transcript (source "transcript"). A child the result
    lists with no transcript copied still gets a row (path null)."""
    runs: dict[int, tuple[str, dict]] = {}
    res = _json(logs / "plan.result.json")
    if isinstance(res, dict):
        for st in res.get("steps") or []:
            for r in st.get("runs") or []:
                if isinstance(r, dict) and "child" in r:
                    runs[int(r["child"])] = (st.get("id"), r)  # a later run of a child replaces
    rows: dict[int, dict] = {}
    cdir = logs / "children"
    for f in sorted(cdir.glob("*.jsonl")) if cdir.is_dir() else []:
        m = CHILD_RE.match(f.name)
        if not m:
            continue
        rows[int(m["num"])] = {"child_id": m["id"], "child": int(m["num"]), "path": f"children/{f.name}",
                               "bytes": f.stat().st_size}
    for num in runs:
        rows.setdefault(num, {"child_id": None, "child": num, "path": None, "bytes": 0})
    out = []
    for num in sorted(rows):
        row = rows[num]
        step, run = runs.get(num, (None, None))
        row["step"], row["attempt"] = step, (run or {}).get("attempt")
        for k in ("model", "provider", "tier", "effort", "cost", "cost_currency"):
            row[k] = (run or {}).get(k)
        if run is not None:
            t = run.get("tokens") or {}
            row["tokens"] = {"in": int(t.get("in") or 0), "cached": int(t.get("cached") or 0), "out": int(t.get("out") or 0)}
            row["rounds"], row["source"] = int(run.get("rounds") or 0), "result"
        else:
            p, c, g, n = transcript_usage(logs / row["path"])
            row["tokens"], row["rounds"], row["source"] = {"in": p, "cached": c, "out": g}, n, "transcript"
        out.append(row)
    return out


def children_totals(index: list) -> "tuple[int, int, int]":
    """(processed, cached, generated) over every child: one tally per child
    (never per event), so a child counts once however many runs it had."""
    return (sum(r["tokens"]["in"] for r in index), sum(r["tokens"]["cached"] for r in index),
            sum(r["tokens"]["out"] for r in index))


class Dun(BaseInstalledAgent):
    @staticmethod
    @override
    def name() -> str:
        return "dun"

    @override
    def get_version_command(self) -> str | None:
        return f"{REMOTE}/dun --version"

    @override
    async def install(self, environment: BaseEnvironment) -> None:
        for f in ("dun", "ca.crt"):
            if not (BIN / f).is_file():
                raise RuntimeError(f"{BIN / f} missing: run make -C examples/harbor bin")
        shell = " ".join(f"{REMOTE}/{f}" for f in ("mcpshell",) if (BIN / f).is_file())
        await self.exec_as_root(environment, f"mkdir -p {REMOTE} {HOME}")
        await environment.upload_dir(BIN, REMOTE)
        effort = os.environ.get("DUN_EFFORT", "low")
        await self.exec_as_root(
            environment,
            f"chmod 755 {REMOTE}/dun {shell} && "
            f"mkdir -p {CTL_DIR} && ln -sf {REMOTE}/dun {CTL_DIR}/dunctl && "
            f"echo {shlex.quote(json.dumps({'level': effort}))} > {HOME}/effort.json && "
            f"chmod -R a+rwX {HOME}",
        )

    @override
    @with_prompt_template
    async def run(self, instruction: str, environment: BaseEnvironment, context: AgentContext) -> None:
        env = {
            "SSL_CERT_FILE": f"{REMOTE}/ca.crt",
            "DUN_HOME": HOME,
            "DUN_URL": os.environ["DUN_URL"],
            "DUN_LLM_KEY": os.environ["DUN_LLM_KEY"],
            "DUN_MODEL": self.model_name or os.environ["DUN_MODEL"],
            "DUN_REASONING": "openai",
            "DUN_NO_AUTOBUILD": "1",
            # Evals run with no memory (USER 2026-11-08): no notes carried
            # between trials. A run that wants memory sets DUN_MEMORY.
            "DUN_MEMORY": os.environ.get("DUN_MEMORY", "0"),
            # And no code and docs search through dund (dun/codesearch.go): a
            # trial's index would outlive it. DUN_CODE_SEARCH=1 turns it on.
            "DUN_CODE_SEARCH": os.environ.get("DUN_CODE_SEARCH", "0"),
            # And no user rules files (dun/rules.go): a trial reads only the
            # task's own AGENTS.md and CLAUDE.md, whatever the image's home
            # holds. DUN_USER_RULES=1 reads them.
            "DUN_USER_RULES": os.environ.get("DUN_USER_RULES", "0"),
            # And no answer-formatting prompt (dun/replyformat.go): no person
            # reads a trial's replies. DUN_FORMAT_PROMPT=1 adds it.
            "DUN_FORMAT_PROMPT": os.environ.get("DUN_FORMAT_PROMPT", "0"),
        }
        # What thinking off (a fold's effort) sends. Unset by default: dun sends
        # "none", and a model that cannot stop thinking (GLM-5.3 on Fireworks)
        # refuses it with a 400 that agentkit learns from and resends once at the
        # lowest level it takes. Pinning "low" here kept thinking ON for folds on
        # a model that can turn it off (Qwen on basalt), and the summary was cut
        # at its cap (2026-12-05). Set DUN_EFFORT_OFF to pin a level anyway.
        if os.environ.get("DUN_EFFORT_OFF"):
            env["DUN_EFFORT_OFF"] = os.environ["DUN_EFFORT_OFF"]
        # DUN_FOLD_DUMP=1: dun writes a fold fixture (internal/foldfix) at every
        # fold into the trial's agent logs, for TestFoldFixtures.
        if os.environ.get("DUN_FOLD_DUMP"):
            env["DUN_FOLD_DUMP"] = "/logs/agent/folds"
        # dun's round limit per turn (default 2000 with --non-interactive, which
        # this runs). A benchmark may set it lower as a cost guard: report it
        # with the results.
        if os.environ.get("DUN_MAX_TURNS"):
            env["DUN_MAX_TURNS"] = os.environ["DUN_MAX_TURNS"]
        # When dun makes the model write the plan: after N rounds with no plan
        # (default 25), or K failed tool results in a row (default 4); and when
        # it makes the model update a plan no node of which moved in S rounds
        # (default 30). 0 is off.
        # DUN_CONTEXT_TOKENS / DUN_MAX_OUTPUT_TOKENS: the model's window and
        # output cap, when the server does not state them (dun/window.go).
        # DUN_HOST_TOOLS (and DUN_SHELL_COMMANDS below) are for an older dun in
        # the bin dir: this tree's dun has no eval and ignores them.
        # DUN_PROFILE=default (or DUN_LEAN=1) is lean mode (docs/lean.md): bash, read and write, the plan
        # a file, dunctl plan|agent|bash|ask|recap through bash. DUN_WORKSPACE_RULES=0 leaves
        # the task dir's AGENTS.md/CLAUDE.md out of the prompt. DUN_PLAN_ADVANCE=0
        # turns lean's plan auto-advance off (the model starts every step).
        # DUN_PLAN_HANDOFF=0 drops the hand-off sentence from its notice.
        # DUN_RETRY_BUDGET / DUN_TURN_RETRY_BUDGET: how long a request and a turn
        # keep retrying transient errors such as a gateway 429 (default 5m each).
        # DUN_REPLAY_REASONING=turn|none: force reasoning replay within a turn
        # on or off for an A/B run (dun/replayreasoning.go; the stderr line
        # "reasoning replay within the turn" names the arm).
        for var in ("DUN_PLAN_NUDGE_ROUNDS", "DUN_PLAN_NUDGE_FAILS", "DUN_PLAN_STALL_ROUNDS",
                    "DUN_CONTEXT_TOKENS", "DUN_MAX_OUTPUT_TOKENS", "DUN_HOST_TOOLS",
                    "DUN_LEAN", "DUN_PROFILE", "DUN_WORKSPACE_RULES", "DUN_PLAN_ADVANCE", "DUN_PLAN_HANDOFF",
                    "DUN_CONDUCT", "DUN_CONDUCT_MAX", "DUN_CONDUCT_ISOLATION", "DUN_SUB_CONTEXT",
                    "DUN_RETRY_BUDGET", "DUN_TURN_RETRY_BUDGET", "DUN_REPLAY_REASONING"):
            if os.environ.get(var):
                env[var] = os.environ[var]
        # An older dun runs its own tools from DUN_HOME, not PATH or its
        # directory: point it at the mcpshell uploaded beside it.
        if (BIN / "mcpshell").is_file():
            env["DUN_MCPSHELL"] = f"{REMOTE}/mcpshell"
        # No profile is defaulted: dun has one mode (lean), and a run names none.
        # The legacy profile was removed (2026-11-30). A baseline arm that needs
        # the old mode points DUN_HARBOR_BIN at a pinned old binary and passes
        # DUN_PROFILE=legacy (or DUN_LEAN=0) itself; a current binary refuses it.
        # DUN_SHELL_COMMANDS=<file name in the bin dir> (make bin copies
        # commands.json with MCPSHELL_VERSION): an older dun's mcpshell
        # declared commands, with DUN_HOST_TOOLS.
        if os.environ.get("DUN_SHELL_COMMANDS"):
            name = Path(os.environ["DUN_SHELL_COMMANDS"]).name
            if not (BIN / name).is_file():
                raise RuntimeError(f"DUN_SHELL_COMMANDS: {BIN / name} missing: run make -C examples/harbor bin")
            env["DUN_SHELL_COMMANDS"] = f"{REMOTE}/{name}"
        # A lean prompt override (internal/harness/leanprompt.go): the host file is
        # uploaded and dun is pointed at it, so a prompt variant needs no build.
        for var in ("DUN_LEAN_PROMPT", "DUN_LEAN_CHILD_PROMPT"):
            host = os.environ.get(var)
            if not host:
                continue
            if not Path(host).is_file():
                raise RuntimeError(f"{var}: no file {host}")
            remote = f"{SEED_DIR}/{var.lower()}.md"
            await self.exec_as_root(environment, f"mkdir -p {SEED_DIR} && chmod a+rwx {SEED_DIR}")
            await environment.upload_file(Path(host), remote)
            await self.exec_as_root(environment, f"chmod a+r {shlex.quote(remote)}")
            env[var] = remote
        # A seed plan: uploaded, then dun starts with it (--plan, lean mode only).
        plan_arg = ""
        # The task's own time limit, so dun warns at 50/75/90% and stops at it
        # (agent_deadline_sec); --timeout stays the 24h backstop.
        dl = agent_deadline_sec(self.logs_dir.parent)
        deadline_arg = f" --deadline {int(dl)}s" if dl else ""
        seed_dir = os.environ.get("DUN_SEED_PLAN_DIR")
        if seed_dir:
            seed = Path(seed_dir) / f"{environment.environment_name}.md"
            if not seed.is_file():
                raise RuntimeError(f"DUN_SEED_PLAN_DIR: no seed plan {seed}")
            remote_plan = f"{SEED_DIR}/{environment.environment_name}.md"
            await self.exec_as_root(environment, f"mkdir -p {SEED_DIR} && chmod a+rwx {SEED_DIR}")
            await environment.upload_file(seed, remote_plan)
            await self.exec_as_root(environment, f"chmod a+r {shlex.quote(remote_plan)}")
            plan_arg = f" --plan {shlex.quote(remote_plan)}"
            env["DUN_PLAN_RESULT"] = PLAN_RESULT
        # The instruction goes in by file, never on the command line: a model's
        # `pkill -f <word from the task>` matches every process whose command line
        # holds that word, and the shell running dun held the whole task text
        # (2026-12-05, mailman: `pkill -f "postfix"` killed dun mid-trial, exit 143).
        event = json.dumps({"type": "user", "content": instruction})
        with tempfile.NamedTemporaryFile("w", suffix=".jsonl", delete=False) as f:
            f.write(event + "\n")
        os.chmod(f.name, 0o644)
        try:
            await environment.upload_file(f.name, TASK)
        finally:
            os.unlink(f.name)
        # The image's own PATH (an ENV in its Dockerfile) stays: dun's dir goes in
        # front. In lean mode only dunctl's dir does, and dun runs by absolute path;
        # the old mode (old_mode: only a pinned old DUN_HARBOR_BIN takes it) puts
        # dun's dir there. Before 2026-12-09 a run naming no profile got the old
        # mode's PATH while a current dun ran lean.
        if old_mode(env):
            path, dun = REMOTE, "dun"
        else:
            path, dun = CTL_DIR, f"{REMOTE}/dun"
        try:
            await self.exec_as_agent(
                environment,
                command=(
                    "mkdir -p /logs/agent; "
                    f"export PATH={path}:$PATH; "
                    # The container is the sandbox, and no one is there to /file add a
                    # path: open every top-level directory to dun's file tools, for
                    # writing, unindexed. Not / itself (dun refuses it), not the
                    # kernel's or harbor's own, and not the workspace (already open).
                    "p=; for d in /*/; do d=${d%/}; [ -L \"$d\" ] && continue; "
                    'case "$d" in /proc|/sys|/dev|/logs|/installed-agent|"$PWD") continue;; esac; '
                    '''p="$p${p:+,}\\"$d\\":{\\"on\\":true,\\"mode\\":\\"write\\",\\"index\\":false}"; done; '''
                    f"printf '{{\"paths\":{{%s}}}}' \"$p\" > {HOME}/paths.json; "
                    f'{dun} --engine --non-interactive --workspace "$PWD" --timeout {TIMEOUT}{deadline_arg}{plan_arg} < {TASK} > {LOG} 2> /logs/agent/dun.stderr; '
                    + EXIT_STATUS
                ),
                env=env,
            )
        finally:
            # Also when Harbor cut the run: children's transcripts are the only
            # per-sub-agent record. A failed copy leaves the run's outcome alone.
            try:
                await self.exec_as_agent(environment, command=COPY_CHILDREN + "true", env={"DUN_HOME": HOME})
            except Exception as e:
                (self.logs_dir / "children.missing").write_text(f"{type(e).__name__}: {e}\n")
        # The result file is written into /logs/agent; a log dir that is not
        # synced back (another environment) is fetched instead.
        if seed_dir and not (self.logs_dir / "plan.result.json").is_file():
            try:
                await environment.download_file(PLAN_RESULT, self.logs_dir / "plan.result.json")
            except Exception as e:  # the run's outcome stands; say why the file is missing
                (self.logs_dir / "plan.result.missing").write_text(f"{type(e).__name__}: {e}\n")

    @override
    def populate_context_post_run(self, context: AgentContext) -> None:
        log = self.logs_dir / "dun.jsonl"
        if not log.is_file():
            return
        totals = usage_totals(log.read_text(errors="replace").splitlines())
        # Children are separate sessions: dun's usage events cover the parent only.
        kids = children_index(self.logs_dir)
        if kids:
            try:
                (self.logs_dir / "children").mkdir(exist_ok=True)
                (self.logs_dir / "children" / "index.json").write_text(json.dumps(kids, indent=1) + "\n")
            except OSError:
                pass
        if totals is None:
            return
        processed, cached, generated = (a + b for a, b in zip(totals, children_totals(kids)))
        context.n_input_tokens = processed + cached
        context.n_cache_tokens = cached
        context.n_output_tokens = generated
        cost = dun_cost(usage_spend(log.read_text(errors="replace").splitlines()))
        source, detail = "dun", None
        if cost is None:
            # Per model: the parent on DUN_MODEL, each child on its own model.
            main = os.environ.get("DUN_MODEL") or self.model_name or ""
            parts = [(main, *totals)] + [(r.get("model") or main, r["tokens"]["in"], r["tokens"]["cached"], r["tokens"]["out"])
                                         for r in kids]
            cost, detail = priced_cost(parts, model_prices())
            source = "prices" if cost is not None else "unknown"
        context.cost_usd = cost
        try:
            (self.logs_dir / "cost.json").write_text(json.dumps({"cost_usd": cost, "source": source, "parts": detail,
                                                                  "children": [{k: r.get(k) for k in ("child", "step", "model", "cost", "cost_currency")}
                                                                               for r in kids]}, indent=1) + "\n")
        except OSError:
            pass
