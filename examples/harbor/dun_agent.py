"""dun as a Harbor installed agent, for running dun on the Harness Leaderboard's
benchmarks (huggingface.co/spaces/joelniklaus/harness-leaderboard) locally.

    harbor run --agent dun_agent:Dun -m fireworks-glm-5p3-flash -p <tasks> ...

Install uploads prebuilt static binaries (make -C examples/harbor bin) instead of
building in the trial container: dun and mcpshell, plus the host's CA bundle,
because many task images have no ca-certificates and dun is a static Go binary.
poly-lsp and raglit stay off, as with dun's defaults.

The model is reached through an OpenAI-compatible endpoint (DUN_URL, DUN_LLM_KEY
from the worker's environment). The reasoning effort is dun's own /effort level,
written to $DUN_HOME/effort.json and sent as reasoning_effort (DUN_REASONING=openai).

dun runs in engine mode (--engine): the JSON event log goes to /logs/agent/dun.jsonl,
and its usage event gives the token counts. cost_usd is priced from those counts
with DUN_PRICE_IN / DUN_PRICE_CACHED / DUN_PRICE_OUT (USD per 1M tokens); without
them it is left unset.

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

Deadline (docs/nudges.md `deadline`): DUN_DEADLINE is the trial's agent timeout (task
timeout, override/max and multiplier as Harbor computes it, read from the trial's
config.json and the task's task.toml) less 60 s. DUN_DEADLINE=0 in the worker's
environment turns it off; another value replaces the computed one.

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
from pathlib import Path
from typing import override

from harbor.agents.installed.base import BaseInstalledAgent, with_prompt_template
from harbor.environments.base import BaseEnvironment
from harbor.models.agent.context import AgentContext

HERE = Path(__file__).resolve().parent
BIN = Path(os.environ.get("DUN_HARBOR_BIN", HERE / "bin"))
REMOTE = "/installed-agent/dun"
# Lean mode's PATH dir: only a dunctl link to dun (docs/lean.md). dun's own
# dir (dun, mcpshell) stays off the model's PATH; dun is run by absolute path.
CTL_DIR = "/installed-agent/dunctl"
HOME = "/installed-agent/dun-home"
LOG = "/logs/agent/dun.jsonl"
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
# keeps dun from running forever if Harbor's is unset.
TIMEOUT = os.environ.get("DUN_HARBOR_TIMEOUT", "3h")


DEADLINE_MARGIN_SEC = 60


def agent_timeout_sec(trial_cfg: dict, task_cfg: dict) -> "float | None":
    """The agent timeout Harbor gives the trial, as Trial._compute_agent_timeout_sec
    does: (override_timeout_sec or task [agent] timeout_sec), capped by max_timeout_sec,
    times agent_timeout_multiplier (else timeout_multiplier). None when unknown."""
    agent = trial_cfg.get("agent") or {}
    base = agent.get("override_timeout_sec") or (task_cfg.get("agent") or {}).get("timeout_sec")
    if not base:
        return None
    mult = trial_cfg.get("agent_timeout_multiplier")
    if mult is None:
        mult = trial_cfg.get("timeout_multiplier")
    if mult is None:
        mult = 1.0
    cap = agent.get("max_timeout_sec")
    return min(base, cap or float("inf")) * mult


def deadline_value(timeout: "float | None", environ=os.environ) -> "str | None":
    """DUN_DEADLINE for the trial: DUN_DEADLINE in the worker's environment wins
    (0 is the opt-out: none is passed); else the agent timeout less a safety margin,
    as seconds ("1740s"). None: pass none."""
    v = environ.get("DUN_DEADLINE")
    if v is not None and v != "":
        return None if v.strip() == "0" else v
    if not timeout or timeout <= 0:
        return None
    d = timeout - DEADLINE_MARGIN_SEC
    if d < 30:  # a very short timeout: the margin would eat it
        d = timeout / 2
    return f"{int(d)}s"


def trial_agent_timeout(logs_dir, environment) -> "float | None":
    """Read the trial's config.json (beside logs_dir, the trial's agent dir) and the
    task's task.toml (beside the environment dir). None when either is unreadable."""
    import tomllib
    try:
        trial_cfg = json.loads((Path(logs_dir).parent / "config.json").read_text())
        task_cfg = tomllib.loads((Path(environment.environment_dir).parent / "task.toml").read_text())
    except Exception:
        return None
    return agent_timeout_sec(trial_cfg, task_cfg)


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
        for f in ("dun", "mcpshell", "ca.crt"):
            if not (BIN / f).is_file():
                raise RuntimeError(f"{BIN / f} missing: run make -C examples/harbor bin")
        await self.exec_as_root(environment, f"mkdir -p {REMOTE} {HOME}")
        await environment.upload_dir(BIN, REMOTE)
        effort = os.environ.get("DUN_EFFORT", "low")
        await self.exec_as_root(
            environment,
            f"chmod 755 {REMOTE}/dun {REMOTE}/mcpshell && "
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
            # GLM-5.3 on Fireworks cannot stop thinking: it refuses reasoning_effort
            # "none", so a fold (effort off) is sent as low instead.
            "DUN_EFFORT_OFF": os.environ.get("DUN_EFFORT_OFF", "low"),
            "DUN_NO_AUTOBUILD": "1",
            # dun runs its own tools from DUN_HOME, not PATH or its directory:
            # point it at the mcpshell uploaded beside it.
            "DUN_MCPSHELL": f"{REMOTE}/mcpshell",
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
        # dun's round limit per turn (default 400). A benchmark may set it lower as
        # a cost guard: report it with the results.
        if os.environ.get("DUN_MAX_TURNS"):
            env["DUN_MAX_TURNS"] = os.environ["DUN_MAX_TURNS"]
        # When dun makes the model write the plan: after N rounds with no plan
        # (default 25), or K failed tool results in a row (default 4); and when
        # it makes the model update a plan no node of which moved in S rounds
        # (default 30). 0 is off.
        # DUN_CONTEXT_TOKENS / DUN_MAX_OUTPUT_TOKENS: the model's window and
        # output cap, when the server does not state them (dun/window.go).
        # DUN_HOST_TOOLS=exec moves exec into the shell's eval as Host.exec
        # (dun/hostfuncs.go); it needs mcpshell v0.17.0 or later in the bin dir.
        # DUN_PROFILE=default (or DUN_LEAN=1) is lean mode (docs/lean.md): bash, read and write, the plan
        # a file, dunctl plan|agent|bash|ask|recap through bash. DUN_WORKSPACE_RULES=0 leaves
        # the task dir's AGENTS.md/CLAUDE.md out of the prompt. DUN_PLAN_ADVANCE=0
        # turns lean's plan auto-advance off (the model starts every step).
        # DUN_PLAN_HANDOFF=0 drops the hand-off sentence from its notice.
        for var in ("DUN_PLAN_NUDGE_ROUNDS", "DUN_PLAN_NUDGE_FAILS", "DUN_PLAN_STALL_ROUNDS",
                    "DUN_CONTEXT_TOKENS", "DUN_MAX_OUTPUT_TOKENS", "DUN_HOST_TOOLS",
                    "DUN_LEAN", "DUN_PROFILE", "DUN_WORKSPACE_RULES", "DUN_PLAN_ADVANCE", "DUN_PLAN_HANDOFF",
                    "DUN_CONDUCT", "DUN_CONDUCT_MAX", "DUN_CONDUCT_ISOLATION", "DUN_SUB_CONTEXT"):
            if os.environ.get(var):
                env[var] = os.environ[var]
        # The default profile is lean mode now. An arm that names neither
        # DUN_PROFILE nor DUN_LEAN runs the old mode, as A2-style arms did,
        # so those comparisons stay reproducible until it is removed.
        if not env.get("DUN_PROFILE") and not env.get("DUN_LEAN"):
            env["DUN_PROFILE"] = "legacy"
        # The wall time dun is told (--deadline via DUN_DEADLINE): the trial's agent
        # timeout less 60 s. DUN_DEADLINE=0 in the worker's environment is the opt-out;
        # another value is passed as given.
        dl = deadline_value(trial_agent_timeout(self.logs_dir, environment))
        if dl:
            env["DUN_DEADLINE"] = dl
        # DUN_SHELL_COMMANDS=<file name in the bin dir> (make bin copies
        # commands.json): mcpshell's declared commands, with DUN_HOST_TOOLS.
        if os.environ.get("DUN_SHELL_COMMANDS"):
            name = Path(os.environ["DUN_SHELL_COMMANDS"]).name
            if not (BIN / name).is_file():
                raise RuntimeError(f"DUN_SHELL_COMMANDS: {BIN / name} missing: run make -C examples/harbor bin")
            env["DUN_SHELL_COMMANDS"] = f"{REMOTE}/{name}"
        # A seed plan: uploaded, then dun starts with it (--plan, lean mode only).
        plan_arg = ""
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
            # --plan is lean mode's: an arm that named no profile runs lean.
            if not os.environ.get("DUN_PROFILE") and not os.environ.get("DUN_LEAN"):
                env["DUN_PROFILE"] = "default"
        event = json.dumps({"type": "user", "content": instruction})
        # The image's own PATH (an ENV in its Dockerfile) stays: dun's dir goes in
        # front. In lean mode only dunctl's dir does, and dun runs by absolute path.
        # (As dun reads it: DUN_PROFILE first, then DUN_LEAN; 0, false, off, no
        # and legacy are the old mode.)
        prof = env.get("DUN_PROFILE", "").strip().lower()
        if prof:
            is_lean = prof in ("default", "lean")
        else:
            is_lean = env.get("DUN_LEAN", "").strip().lower() not in ("", "0", "false", "off", "no")
        if is_lean:
            path, dun = CTL_DIR, f"{REMOTE}/dun"
        else:
            path, dun = REMOTE, "dun"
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
                    f"printf '%s\\n' {shlex.quote(event)} | "
                    f'{dun} --engine --non-interactive --workspace "$PWD" --timeout {TIMEOUT}{plan_arg} > {LOG} 2> /logs/agent/dun.stderr; '
                    "echo dun exit $? >> /logs/agent/dun.stderr"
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
        prices = [os.environ.get(k) for k in ("DUN_PRICE_IN", "DUN_PRICE_CACHED", "DUN_PRICE_OUT")]
        if all(prices):
            pin, pcached, pout = (float(p) / 1e6 for p in prices)  # type: ignore[arg-type]
            context.cost_usd = processed * pin + cached * pcached + generated * pout
