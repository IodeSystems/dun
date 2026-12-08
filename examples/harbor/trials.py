"""run.sh's reading of a harbor job's trials: which one stops the run, and which
are dun errors.

  python3 trials.py check JOB_DIR AGENT   # why the run stops, or nothing
  python3 trials.py dun-errors OUT_DIR    # every dun-error trial, one a line

A trial is one of three (Carl 2026-12-07):

- scored: it finished, or harbor's agent timeout ended it (AgentTimeoutError),
  or dun's own --timeout did (dun exits 0 then). The model's outcome.
- a dun error: harbor raised NonZeroAgentExitCodeError and the "dun exit N"
  line the adapter appends to agent/dun.stderr says a status other than 3:
  dun itself broke (1: a 400 for a request it built, an unexpected error).
  It fails visibly instead of hiding among the model's 0.0 scores, and the
  run goes on.
- a stop: dun exit 3 (the model endpoint failed: every later trial would be
  noise), any other trial exception (RewardFileNotFoundError is a broken test
  shim), a nonzero exit with no "dun exit" line, or dun ending before its
  first model request (a dun error too, but one every later trial repeats).
"""
import json
import pathlib
import re
import sys

ENDPOINT = 3  # cmd/dun/headless_exit.go exitEndpoint
DUN_EXIT = re.compile(r"^dun exit (\d+)\s*$")


def dun_exit(trial: pathlib.Path) -> "int | None":
    """The status on the last "dun exit N" line of the trial's dun.stderr."""
    err = trial / "agent" / "dun.stderr"
    if not err.exists():
        return None
    code = None
    for line in err.read_text(errors="replace").splitlines():
        m = DUN_EXIT.match(line)
        if m:
            code = int(m.group(1))
    return code


def last_said(trial: pathlib.Path) -> str:
    """dun's last stderr line, not counting the adapter's "dun exit" line."""
    err = trial / "agent" / "dun.stderr"
    if not err.exists():
        return "no stderr"
    lines = [l for l in err.read_text(errors="replace").strip().splitlines() if not DUN_EXIT.match(l)]
    return lines[-1] if lines else ""


def classify(trial: pathlib.Path, agent: str) -> "tuple[str, str]":
    """("ok" | "dun-error" | "stop", why) for the trial dir holding result.json."""
    r = json.loads((trial / "result.json").read_text())
    exc = (r.get("exception_info") or {}).get("exception_type")
    kind = "ok"
    if exc == "NonZeroAgentExitCodeError" and agent == "dun":
        code = dun_exit(trial)
        if code is None:
            return "stop", f"{exc} with no dun exit line"
        if code == ENDPOINT:
            return "stop", f"dun exit {code}: the model endpoint failed ({last_said(trial)})"
        kind = "dun-error"
    elif exc and exc != "AgentTimeoutError":
        return "stop", exc
    if agent != "dun":
        return kind, ""  # the request count below reads dun's own log
    log = trial / "agent" / "dun.jsonl"
    reqs = 0
    if log.exists():
        with log.open(errors="replace") as f:
            reqs = sum('"type":"request"' in l for l in f)
    if reqs == 0:
        return "stop", f"dun made no model request ({last_said(trial)})"
    if kind == "dun-error":
        return kind, f"dun exit {dun_exit(trial)} ({last_said(trial)})"
    return kind, ""


def trials(root: pathlib.Path, pattern: str):
    return sorted(p.parent for p in root.glob(pattern))


def check(job: pathlib.Path, agent: str) -> str:
    """Why job's trials stop the run ("<trial>: why"), or ""."""
    for t in trials(job, "*__*/result.json"):
        kind, why = classify(t, agent)
        if kind == "stop":
            return f"{t.name}: {why}"
    return ""


def dun_errors(out: pathlib.Path) -> "list[str]":
    """Every dun-error trial under a jobs dir, "<job>/<trial>: why"."""
    rows = []
    for t in trials(out, "*/*__*/result.json"):
        kind, why = classify(t, "dun")
        if kind == "dun-error":
            rows.append(f"{t.parent.name}/{t.name}: {why}")
    return rows


def main(argv: "list[str]") -> int:
    if len(argv) == 4 and argv[1] == "check":
        why = check(pathlib.Path(argv[2]), argv[3])
        if why:
            print(why)
        return 0
    if len(argv) == 3 and argv[1] == "dun-errors":
        for row in dun_errors(pathlib.Path(argv[2])):
            print(row)
        return 0
    print("usage: trials.py check JOB_DIR AGENT | trials.py dun-errors OUT_DIR", file=sys.stderr)
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv))
