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
"""

from __future__ import annotations

import json
import os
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
# dun's own cut. Harbor's per-task agent timeout is the one that decides; this only
# keeps dun from running forever if Harbor's is unset.
TIMEOUT = os.environ.get("DUN_HARBOR_TIMEOUT", "3h")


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
        if totals is None:
            return
        processed, cached, generated = totals
        context.n_input_tokens = processed + cached
        context.n_cache_tokens = cached
        context.n_output_tokens = generated
        prices = [os.environ.get(k) for k in ("DUN_PRICE_IN", "DUN_PRICE_CACHED", "DUN_PRICE_OUT")]
        if all(prices):
            pin, pcached, pout = (float(p) / 1e6 for p in prices)  # type: ignore[arg-type]
            context.cost_usd = processed * pin + cached * pcached + generated * pout
