"""Harbor's built-in pi agent with explicit context and compaction settings, for an
A/B against dun (dun_agent.py) on the same local model.

    PI_CONTEXT_WINDOW=102400 PI_MAX_TOKENS=16384 \\
    PI_RESERVE_TOKENS=18432 PI_KEEP_RECENT_TOKENS=46000 \\
    harbor run --agent pi_agent:Pi --model <provider/model> --agent-kwarg model_api=openai-completions ...

pi compacts when context tokens > contextWindow - reserveTokens
(pi dist/core/compaction/compaction.js:176): 102400 - 18432 = 83968, the same point
as dun with DUN_CONTEXT_TOKENS=102400 DUN_MAX_OUTPUT_TOKENS=16384.

Knobs (each is omitted when unset, so pi's own default applies: window 128000,
maxTokens 16384, reserveTokens 16384, keepRecentTokens 20000):
  PI_CONTEXT_WINDOW      model.contextWindow in models.json
  PI_MAX_TOKENS          model.maxTokens in models.json
  PI_INPUT               model.input in models.json (text,image for a vision endpoint)
  PI_RESERVE_TOKENS      settings.json compaction.reserveTokens
  PI_KEEP_RECENT_TOKENS  settings.json compaction.keepRecentTokens
Compaction stays enabled.

Both files go to /tmp/harbor-pi-agent, the PI_CODING_AGENT_DIR that Harbor's Pi sets
for a custom endpoint (--agent-kwarg model_api=... plus a base URL). pi reads
<agent dir>/settings.json as its global settings (dist/config.js getSettingsPath). With
no custom endpoint Harbor leaves PI_CODING_AGENT_DIR unset, so these settings would not
be read: Pi.run is not changed here.
"""

from __future__ import annotations

import json
import os
import shlex
from typing import Any, override

from harbor.agents.installed.pi import _MODELS_FILENAME, _REMOTE_PI_CONFIG_DIR, Pi as _Pi
from harbor.environments.base import BaseEnvironment

SETTINGS_FILENAME = "settings.json"


def _env_int(name: str) -> int | None:
    v = os.environ.get(name)
    return int(v) if v else None


# Debian bullseye's mirrors moved to archive.debian.org: harbor's pi install
# (`apt-get install curl`) fails there with exit 100, before pi exists
# (2026-12-05: qemu-startup and qemu-alpine-ssh). dun, a static binary, needs no apt.
_BULLSEYE_ARCHIVE = (
    "grep -q bullseye /etc/os-release 2>/dev/null && [ -f /etc/apt/sources.list ] && "
    "sed -i 's#deb.debian.org/debian-security#archive.debian.org/debian-security#; "
    "s#deb.debian.org/debian #archive.debian.org/debian #' /etc/apt/sources.list || true"
)


class Pi(_Pi):
    @override
    async def ensure_system_dependencies(self, environment, dependencies) -> None:
        if dependencies:
            await environment.exec(command=_BULLSEYE_ARCHIVE, user="root")
        await super().ensure_system_dependencies(environment, dependencies)

    @override
    async def run(self, instruction: str, environment, context) -> None:
        # Harbor passes the instruction to pi as a bare argument: one that starts
        # with "-" is parsed as an option ("Error: Unknown option: - You are
        # given ...", 2026-12-05: pytorch-model-recovery), and pi exits before
        # its first request. A leading newline keeps it an argument and leaves
        # the text the model reads unchanged but for that newline.
        if instruction.startswith("-"):
            instruction = "\n" + instruction
        await super().run(instruction, environment, context)

    @override
    def _build_custom_models_json(self, access, model_id) -> dict[str, Any] | None:
        cfg = super()._build_custom_models_json(access, model_id)
        if cfg is None:
            return None
        model = cfg["providers"]["harbor-endpoint"]["models"][0]
        for field, var in (("contextWindow", "PI_CONTEXT_WINDOW"), ("maxTokens", "PI_MAX_TOKENS")):
            if (v := _env_int(var)) is not None:
                model[field] = v
        # The model's input modalities. pi treats a custom model with no "input" as
        # text-only (provider-composer: definition.input ?? ["text"]) and then never
        # sends a tool result's image: the model gets "(see attached image)" and no
        # image (2026-12-05, code-from-image: "I can't directly read the image").
        # PI_INPUT=text,image declares an endpoint with vision; pi then attaches the
        # image in a user message after the tool result, as dun's agentkit does.
        if v := os.environ.get("PI_INPUT"):
            model["input"] = [x.strip() for x in v.split(",") if x.strip()]
        return cfg

    def _build_settings_json(self) -> dict[str, Any] | None:
        compaction: dict[str, Any] = {"enabled": True}
        for field, var in (("reserveTokens", "PI_RESERVE_TOKENS"), ("keepRecentTokens", "PI_KEEP_RECENT_TOKENS")):
            if (v := _env_int(var)) is not None:
                compaction[field] = v
        # pi compacts at contextWindow - reserveTokens but asks for maxTokens on every
        # request, and ends the run when the endpoint refuses prompt + maxTokens over
        # the window (no compaction, no retry). Its default reserve (16384) fits its
        # default maxTokens; a larger PI_MAX_TOKENS needs a reserve at least that big,
        # plus room for pi's token estimate running low (2026-12-05,
        # make-doom-for-mips: maxTokens 32768, a 104816-token prompt refused, run over).
        mt = _env_int("PI_MAX_TOKENS")
        if mt is not None and "reserveTokens" not in compaction:
            compaction["reserveTokens"] = mt + 8192
        if len(compaction) == 1:
            return None
        return {"compaction": compaction}

    @override
    async def _write_custom_models_json(self, environment: BaseEnvironment, models_json: dict[str, Any]) -> None:
        await super()._write_custom_models_json(environment, models_json)
        settings = self._build_settings_json()
        if settings is None:
            return
        path = (_REMOTE_PI_CONFIG_DIR / SETTINGS_FILENAME).as_posix()
        await self._upload_config_text(
            environment,
            content=json.dumps(settings, indent=2) + "\n",
            remote_path=path,
            filename=SETTINGS_FILENAME,
        )
        await self.exec_as_agent(environment, command=f"chmod 600 {shlex.quote(path)}")
