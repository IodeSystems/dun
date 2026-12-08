"""Compare harbor arms: pass rates, a paired per-task difference with a
bootstrap interval, and an exact sign test on per-task wins.

  python3 -I compare.py [--jobs DIR] [--exclude TASKS] [--seed N] [--cost] \
      NAME=GLOB[,GLOB] NAME=GLOB[,GLOB] ...

Each arm is a name and one or more globs of job dirs (relative to --jobs,
default ./jobs, or absolute). A job dir holds trials either directly
(<job>/<task>__<rand>/result.json) or one level down, as CONCURRENCY runs
write them (<job>/<subdir>/<task>__<rand>/result.json).

A trial is scored, or excluded and counted by reason:
- unfinished: result.json has no finished_at (the run is still going, or died).
- trials.py's "stop" (the harness failed: an endpoint failure, a broken shim,
  dun ending before its first request) and "dun-error" (dun broke; not the
  model's score), as run.sh reads them.
- server pause: a failed trial whose dun.stderr says "429 backpressure" or
  "retry budget" (the shared server paused it). A pass despite a pause is kept.
- no reward: no exception and no verifier reward.
An agent timeout with no reward scores 0.

--exclude takes task names, comma-separated, or a file of names (whitespace-
separated); repeatable. Each table is then shown with and without them. Task
names drop a "harbor-tasks-" prefix (run.sh's converted-task dirs).

The paired comparison is each later arm against the first, on the tasks both
scored: per-task pass counts side by side; the difference in pooled pass rate
(B - A) with a 95% percentile interval from a bootstrap over tasks (a task's
attempts are resampled together, so the interval counts tasks, not trials);
and an exact two-sided sign test on the tasks where one arm's per-task rate
beat the other's (ties dropped; McNemar's exact test on per-task wins).

--cost adds, per arm, tokens and agent minutes per pass, from result.json's
agent_result and agent_execution, and USD per pass from agent/cost.json.
"""
import argparse
import datetime
import glob
import json
import math
import pathlib
import random
import sys
from collections import Counter

HERE = pathlib.Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import trials  # noqa: E402

PAUSE = ("429 backpressure", "retry budget")
BOOT = 10000


def task_of(trial: pathlib.Path, r: dict) -> str:
    name = (r.get("task_name") or "").split("/")[-1] or trial.name.split("__")[0]
    return name.removeprefix("harbor-tasks-")


def reward_of(trial: pathlib.Path, r: dict) -> "float | None":
    rw = ((r.get("verifier_result") or {}).get("rewards") or {}).get("reward")
    if rw is None:
        f = trial / "verifier" / "reward.txt"
        if f.exists():
            try:
                rw = float(f.read_text().strip())
            except ValueError:
                rw = None
    return rw


def paused(trial: pathlib.Path) -> bool:
    e = trial / "agent" / "dun.stderr"
    return e.exists() and any(k in e.read_text(errors="replace") for k in PAUSE)


def _ts(s: str) -> datetime.datetime:
    return datetime.datetime.fromisoformat(s.replace("Z", "+00:00"))


def cost_of(trial: pathlib.Path, r: dict) -> dict:
    a = r.get("agent_result") or {}
    ex = r.get("agent_execution") or {}
    secs = 0.0
    if ex.get("started_at") and ex.get("finished_at"):
        secs = (_ts(ex["finished_at"]) - _ts(ex["started_at"])).total_seconds()
    usd = a.get("cost_usd") or 0.0
    cj = trial / "agent" / "cost.json"
    if cj.exists():
        try:
            usd = json.loads(cj.read_text()).get("cost_usd") or usd
        except ValueError:
            pass
    return dict(tin=a.get("n_input_tokens") or 0, tcache=a.get("n_cache_tokens") or 0,
                tout=a.get("n_output_tokens") or 0, secs=secs, usd=usd)


def read_trial(trial: pathlib.Path) -> dict:
    """{"task", "passed" (0/1) or "excluded" (reason), "cost"}."""
    r = json.loads((trial / "result.json").read_text())
    row = {"task": task_of(trial, r), "trial": trial}
    if not r.get("finished_at"):
        return {**row, "excluded": "unfinished"}
    agent = (r.get("agent_info") or {}).get("name") or ""
    if agent != "dun" and (trial / "agent" / "dun.stderr").exists():
        agent = "dun"
    kind, why = trials.classify(trial, agent)
    if kind != "ok":
        return {**row, "excluded": f"{kind}: {why.split(' (')[0]}"}
    rw = reward_of(trial, r)
    passed = int(rw is not None and rw >= 1)
    if not passed and paused(trial):
        return {**row, "excluded": "server pause"}
    if rw is None:
        exc = (r.get("exception_info") or {}).get("exception_type")
        if exc != "AgentTimeoutError":
            return {**row, "excluded": "no reward"}
    return {**row, "passed": passed, "cost": cost_of(trial, r)}


def job_dirs(jobs: pathlib.Path, globs: str) -> "list[pathlib.Path]":
    out = []
    for g in globs.split(","):
        g = g.strip()
        if not g:
            continue
        hits = glob.glob(g) if pathlib.Path(g).is_absolute() else [str(p) for p in jobs.glob(g)]
        out += [pathlib.Path(h) for h in sorted(hits) if pathlib.Path(h).is_dir()]
    return out


def read_arm(jobs: pathlib.Path, globs: str) -> "tuple[list[dict], list[pathlib.Path]]":
    dirs = job_dirs(jobs, globs)
    seen, rows = set(), []
    for d in dirs:
        for rf in sorted(list(d.glob("*__*/result.json")) + list(d.glob("*/*__*/result.json"))):
            if rf.parent in seen:
                continue
            seen.add(rf.parent)
            rows.append(read_trial(rf.parent))
    return rows, dirs


def scored(rows, exclude=frozenset()):
    return [r for r in rows if "passed" in r and r["task"] not in exclude]


def per_task(rows) -> "dict[str, tuple[int, int]]":
    """task -> (passes, trials) over scored rows."""
    out = {}
    for r in rows:
        p, n = out.get(r["task"], (0, 0))
        out[r["task"]] = (p + r["passed"], n + 1)
    return out


def rate(p: int, n: int) -> str:
    return f"{p}/{n} {p / n:6.1%}" if n else f"{p}/{n}    n/a"


def pooled(tasks, a, b) -> float:
    pa = sum(a[t][0] for t in tasks)
    na = sum(a[t][1] for t in tasks)
    pb = sum(b[t][0] for t in tasks)
    nb = sum(b[t][1] for t in tasks)
    return pb / nb - pa / na


def bootstrap(a, b, seed: int, n: int = BOOT) -> "tuple[float, float, float]":
    """(diff, lo, hi): pooled rate B - A on the common tasks and its 95%
    percentile interval, resampling tasks with their attempts kept together."""
    tasks = sorted(set(a) & set(b))
    diff = pooled(tasks, a, b)
    rng = random.Random(seed)
    k = len(tasks)
    ds = sorted(pooled([tasks[rng.randrange(k)] for _ in range(k)], a, b) for _ in range(n))
    return diff, ds[int(0.025 * n)], ds[min(n - 1, int(math.ceil(0.975 * n)) - 1)]


def sign_test(wins: int, losses: int) -> float:
    """Exact two-sided binomial p for wins vs losses at 1/2 (ties dropped)."""
    m = wins + losses
    if m == 0:
        return 1.0
    k = min(wins, losses)
    tail = sum(math.comb(m, i) for i in range(k + 1)) / 2 ** m
    return min(1.0, 2 * tail)


def arm_report(name, rows, exclude) -> "list[str]":
    s = scored(rows)
    ex = Counter(r["excluded"] for r in rows if "excluded" in r)
    line = f"{name:14}{rate(sum(r['passed'] for r in s), len(s)):>16}"
    if exclude:
        sx = scored(rows, exclude)
        line += f"{rate(sum(r['passed'] for r in sx), len(sx)):>16}"
    line += f"  {len(per_task(s)):>5}  {sum(ex.values()):>8}"
    out = [line]
    for why, c in sorted(ex.items()):
        out.append(f"{'':16}excluded {c}: {why}")
    return out


def cost_report(name, rows, exclude) -> str:
    s = scored(rows, exclude)
    p = sum(r["passed"] for r in s)
    if not s:
        return f"{name:14}  no scored trials"
    tin = sum(r["cost"]["tin"] for r in s)
    tc = sum(r["cost"]["tcache"] for r in s)
    tout = sum(r["cost"]["tout"] for r in s)
    mins = sum(r["cost"]["secs"] for r in s) / 60
    usd = sum(r["cost"]["usd"] for r in s)
    cache = f"{tc / tin:6.1%}" if tin else "   n/a"
    if not p:
        return f"{name:14}{len(s):>5}{0:>6}  no passes{'':>8}{cache}"
    return (f"{name:14}{len(s):>5}{p:>6}{tin / p / 1e6:>9.2f}M{tout / p / 1e3:>8.1f}k"
            f"{cache:>8}{mins / p:>8.1f}{usd / p:>10.4f}")


def paired_report(na, ra, nb, rb, exclude, seed) -> "list[str]":
    a, b = per_task(scored(ra, exclude)), per_task(scored(rb, exclude))
    common = sorted(set(a) & set(b))
    only = sorted(set(a) ^ set(b))
    out = []
    if not common:
        return ["  no task scored in both arms"]
    w = max(len(t) for t in common)
    out.append(f"  {'task':{w}}  {na:>8}  {nb:>8}  {nb} vs {na}")
    wins = losses = 0
    for t in common:
        pa, ta = a[t]
        pb, tb = b[t]
        d = pb / tb - pa / ta
        mark = "+" if d > 0 else "-" if d < 0 else "="
        wins += d > 0
        losses += d < 0
        out.append(f"  {t:{w}}  {f'{pa}/{ta}':>8}  {f'{pb}/{tb}':>8}  {mark}")
    if only:
        out.append(f"  not in both (left out): {', '.join(only)}")
    diff, lo, hi = bootstrap(a, b, seed)
    pa = sum(a[t][0] for t in common), sum(a[t][1] for t in common)
    pb = sum(b[t][0] for t in common), sum(b[t][1] for t in common)
    out.append(f"  on {len(common)} common tasks: {na} {rate(*pa).strip()}, {nb} {rate(*pb).strip()}")
    out.append(f"  difference {nb} - {na}: {diff:+.1%}, 95% interval [{lo:+.1%}, {hi:+.1%}]"
               f" (paired bootstrap over tasks, {BOOT} resamples, seed {seed})")
    if lo <= 0 <= hi:
        out.append("  the interval includes 0: these runs do not show a difference")
    else:
        out.append(f"  the interval excludes 0: {nb if diff > 0 else na} is better on these tasks")
    p = sign_test(wins, losses)
    out.append(f"  per-task wins: {nb} {wins}, {na} {losses}, ties {len(common) - wins - losses};"
               f" exact sign test p = {p:.3f}")
    return out


def load_exclude(items) -> "frozenset[str]":
    out = set()
    for it in items or []:
        p = pathlib.Path(it)
        names = p.read_text().split() if p.is_file() else it.split(",")
        out |= {n.strip().removeprefix("harbor-tasks-") for n in names if n.strip()}
    return frozenset(out)


def main(argv) -> int:
    ap = argparse.ArgumentParser(description="Compare harbor arms (see the module doc).")
    ap.add_argument("arms", nargs="+", metavar="NAME=GLOB[,GLOB]")
    ap.add_argument("--jobs", default=str(HERE / "jobs"), help="dir the globs are relative to")
    ap.add_argument("--exclude", action="append", help="tasks (comma list) or a file of them")
    ap.add_argument("--seed", type=int, default=0, help="bootstrap seed (default 0)")
    ap.add_argument("--cost", action="store_true", help="add tokens / minutes / USD per pass")
    args = ap.parse_args(argv)
    jobs = pathlib.Path(args.jobs).expanduser()
    exclude = load_exclude(args.exclude)

    arms = []
    for spec in args.arms:
        name, sep, globs = spec.partition("=")
        if not sep or not name or not globs:
            print(f"compare.py: arm {spec!r} is not NAME=GLOB[,GLOB]", file=sys.stderr)
            return 2
        rows, dirs = read_arm(jobs, globs)
        if not dirs:
            print(f"compare.py: arm {name}: no job dir matches {globs!r} under {jobs}", file=sys.stderr)
            return 2
        arms.append((name, rows, dirs))

    print("jobs:")
    for name, _, dirs in arms:
        print(f"  {name}: {', '.join(d.name for d in dirs)}")
    print()
    head = f"{'arm':14}{'all':>16}"
    if exclude:
        head += f"{'without excl.':>16}"
    print(head + f"  {'tasks':>5}  {'excluded':>8}")
    for name, rows, _ in arms:
        print("\n".join(arm_report(name, rows, exclude)))
    if exclude:
        print(f"excluded tasks: {', '.join(sorted(exclude))}")

    if args.cost:
        for ex, label in [(frozenset(), "all tasks")] + ([(exclude, "without excluded tasks")] if exclude else []):
            print(f"\ncost per pass ({label}; scored trials' totals / passes):")
            print(f"{'arm':14}{'n':>5}{'pass':>6}{'in tok':>10}{'out tok':>9}{'cached':>8}{'min':>8}{'USD':>10}")
            for name, rows, _ in arms:
                print(cost_report(name, rows, ex))

    if len(arms) >= 2:
        na, ra, _ = arms[0]
        sets = [(frozenset(), "all tasks")] + ([(exclude, "without excluded tasks")] if exclude else [])
        for nb, rb, _ in arms[1:]:
            for ex, label in sets:
                print(f"\npaired: {nb} vs {na} ({label})")
                print("\n".join(paired_report(na, ra, nb, rb, ex, args.seed)))
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
