"""Unit tests for dun_agent's children copy, usage aggregation and arm env
(no Harbor, no container): python3 -m unittest examples/harbor/test_dun_agent.py"""
import importlib
import json
import os
import subprocess
import sys
import tempfile
import types
import unittest
from pathlib import Path

# dun_agent imports harbor at module level; stub it when it is not installed.
for name in ("harbor", "harbor.agents", "harbor.agents.installed", "harbor.agents.installed.base",
             "harbor.environments", "harbor.environments.base", "harbor.models", "harbor.models.agent",
             "harbor.models.agent.context"):
    sys.modules.setdefault(name, types.ModuleType(name))
b = sys.modules["harbor.agents.installed.base"]
b.BaseInstalledAgent = getattr(b, "BaseInstalledAgent", object)
b.with_prompt_template = getattr(b, "with_prompt_template", lambda f: f)
sys.modules["harbor.environments.base"].BaseEnvironment = object
sys.modules["harbor.models.agent.context"].AgentContext = object

sys.path.insert(0, str(Path(__file__).resolve().parent))
import dun_agent as da  # noqa: E402


def entry(p, c, g, usage=True):
    e = {"Kind": "assistant", "Content": "x"}
    if usage:
        e["Usage"] = {"processed": p, "cached": c, "generated": g}
    return json.dumps(e)


class T(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.root = Path(self.tmp.name)
        self.addCleanup(self.tmp.cleanup)

    def fake_home(self):
        sess = self.root / "home" / "sessions" / "proj"
        sess.mkdir(parents=True)
        (sess / "S1.jsonl").write_text(entry(1, 1, 1) + "\n")  # the parent: not copied
        (sess / "S1.sub1.jsonl").write_text(entry(100, 50, 10) + "\n" + entry(200, 100, 20) + "\n")
        (sess / "S1.sub1.agent.json").write_text('{"state":"idle"}')
        (sess / "S1.sub1.recap1.jsonl").write_text(entry(9, 9, 9) + "\n")  # folded: not copied
        (sess / "S1.sub2.jsonl").write_text(entry(7, 3, 2) + "\n" + entry(0, 0, 0, usage=False) + "\n")
        return self.root / "home"

    def test_shell_copy(self):
        home = self.fake_home()
        out = self.root / "logs" / "children"
        cmd = da.COPY_CHILDREN.replace(da.CHILDREN, str(out)) + "true"
        subprocess.run(["bash", "-c", cmd], env={"DUN_HOME": str(home), "PATH": "/usr/bin:/bin"}, check=True)
        self.assertEqual(sorted(p.name for p in out.iterdir()),
                         ["S1.sub1.agent.json", "S1.sub1.jsonl", "S1.sub2.jsonl"])

    def logs(self):
        logs = self.root / "logs"
        (logs / "children").mkdir(parents=True)
        for n, body in (("S1.sub1.jsonl", entry(100, 50, 10) + "\n" + entry(200, 100, 20) + "\n"),
                        ("S1.sub2.jsonl", entry(7, 3, 2) + "\n"), ("S1.sub1.agent.json", "{}")):
            (logs / "children" / n).write_text(body)
        return logs

    def test_index_result_vs_transcript(self):
        logs = self.logs()
        res = {"steps": [{"id": "2", "runs": [
            {"child": 1, "attempt": 1, "tokens": {"in": 1, "cached": 1, "out": 1}, "rounds": 1},
            {"child": 1, "attempt": 2, "tokens": {"in": 300, "cached": 150, "out": 30}, "rounds": 2}]}]}
        (logs / "plan.result.json").write_text(json.dumps(res))
        idx = {r["child"]: r for r in da.children_index(logs)}
        self.assertEqual(idx[1]["step"], "2")
        self.assertEqual(idx[1]["path"], "children/S1.sub1.jsonl")
        self.assertEqual(idx[1]["tokens"], {"in": 300, "cached": 150, "out": 30})  # last, not summed
        self.assertEqual(idx[1]["source"], "result")
        self.assertEqual(idx[2]["tokens"], {"in": 7, "cached": 3, "out": 2})  # transcript fallback
        self.assertEqual((idx[2]["source"], idx[2]["step"], idx[2]["rounds"]), ("transcript", None, 1))
        self.assertEqual(da.children_totals(list(idx.values())), (307, 153, 32))

    def test_result_child_without_transcript(self):
        logs = self.root / "logs"
        logs.mkdir()
        (logs / "plan.result.json").write_text(json.dumps({"steps": [{"id": "1", "runs": [
            {"child": 3, "tokens": {"in": 5, "cached": 1, "out": 2}}]}]}))
        idx = da.children_index(logs)
        self.assertEqual((idx[0]["child"], idx[0]["path"], idx[0]["step"]), (3, None, "1"))

    def test_no_children(self):
        logs = self.root / "logs"
        logs.mkdir()
        self.assertEqual(da.children_index(logs), [])

    def test_usage_totals_last_not_sum(self):
        lines = [json.dumps({"type": "usage", "processed": p, "cached": c, "generated": g})
                 for p, c, g in ((10, 5, 1), (30, 15, 3))]
        self.assertEqual(da.usage_totals(lines), (30, 15, 3))

    def test_dun_cost_only_when_whole(self):
        sp = {"currency": "USD", "session_cost": 1.5, "calls": 4, "costed_calls": 4}
        self.assertEqual(da.dun_cost(sp), 1.5)
        self.assertIsNone(da.dun_cost({**sp, "costed_calls": 3}))  # partial: not the run's cost
        self.assertIsNone(da.dun_cost({**sp, "mixed": True}))
        self.assertIsNone(da.dun_cost({**sp, "currency": "credits"}))
        self.assertIsNone(da.dun_cost({"calls": 4, "costed_calls": 0}))
        self.assertEqual(da.dun_cost({**sp, "currency": "USD estimate"}), 1.5)
        lines = [json.dumps({"type": "usage", "spend": {"session_cost": 1}}), json.dumps({"type": "usage"})]
        self.assertIsNone(da.usage_spend(lines))  # the last usage event stands

    def test_priced_per_model(self):
        env = {"DUN_MODEL": "big", "DUN_PRICE_IN": "2", "DUN_PRICE_CACHED": "1", "DUN_PRICE_OUT": "8",
               "DUN_PRICES": json.dumps({"small": {"in": 0.5, "cached": 0.1, "out": 1}})}
        prices = da.model_prices(env)
        cost, detail = da.priced_cost([("big", 1_000_000, 0, 0), ("small", 0, 0, 2_000_000)], prices)
        self.assertAlmostEqual(cost, 2.0 + 2.0)
        self.assertEqual([d["model"] for d in detail], ["big", "small"])
        cost, detail = da.priced_cost([("big", 1, 0, 0), ("other", 1, 0, 0)], prices)
        self.assertIsNone(cost)  # no price for a model: unknown, not another model's rate
        self.assertIsNone(detail[1]["cost"])

    def test_index_carries_model_and_cost(self):
        logs = self.root / "logs"
        logs.mkdir()
        (logs / "plan.result.json").write_text(json.dumps({"steps": [{"id": "1", "runs": [
            {"child": 1, "model": "small", "provider": "gw", "tier": "fast", "effort": "low", "cost": 0.25,
             "cost_currency": "USD", "tokens": {"in": 5, "cached": 1, "out": 2}}]}]}))
        r = da.children_index(logs)[0]
        self.assertEqual((r["model"], r["provider"], r["tier"], r["effort"], r["cost"]), ("small", "gw", "fast", "low", 0.25))

    def test_exit_status_passes_every_nonzero_on(self):
        # The adapter's tail after dun: every status reaches harbor (a nonzero
        # one fails the trial), and dun.stderr ends with "dun exit N", which
        # run.sh reads to tell a dun error (1) from a dead endpoint (3).
        err = self.root / "dun.stderr"
        tail = da.EXIT_STATUS.replace("/logs/agent/dun.stderr", str(err))
        for rc in (0, 1, 3, 143):
            err.write_text("dun: something\n")
            got = subprocess.run(["bash", "-c", f"(exit {rc}); {tail}"]).returncode
            self.assertEqual(got, rc)
            self.assertEqual(err.read_text().splitlines()[-1], f"dun exit {rc}")


    def test_agent_deadline_from_trial_config(self):
        # Harbor tells only its oracle the agent timeout: the adapter resolves
        # it from the trial's config.json and the task's task.toml, as harbor
        # does, less a margin (i_1m947a0bxegaphw0pbj789, 2026-12-07).
        with tempfile.TemporaryDirectory() as d:
            d = Path(d)
            task = d / "task"
            task.mkdir()
            (task / "task.toml").write_text("[agent]\ntimeout_sec = 900.0\n")
            trial = d / "trial"
            trial.mkdir()
            cfg = {"task": {"path": str(task)}, "agent_timeout_multiplier": 4.0,
                   "agent": {"override_timeout_sec": None, "max_timeout_sec": None}}
            (trial / "config.json").write_text(json.dumps(cfg))
            self.assertEqual(da.agent_deadline_sec(trial), 3600 - 180)  # 5% of 3600
            cfg["agent"]["max_timeout_sec"] = 100.0  # capped before the multiplier
            (trial / "config.json").write_text(json.dumps(cfg))
            self.assertEqual(da.agent_deadline_sec(trial), 400 - 60)  # at least 60 s
            cfg["agent"]["override_timeout_sec"] = 50.0
            cfg["agent"]["max_timeout_sec"] = None
            cfg["agent_timeout_multiplier"] = 1.0
            (trial / "config.json").write_text(json.dumps(cfg))
            self.assertEqual(da.agent_deadline_sec(trial), 25)  # never under half
            (task / "task.toml").write_text("[verifier]\ntimeout_sec = 60.0\n")
            cfg["agent"]["override_timeout_sec"] = None
            (trial / "config.json").write_text(json.dumps(cfg))
            self.assertIsNone(da.agent_deadline_sec(trial))  # no agent timeout
            self.assertIsNone(da.agent_deadline_sec(d / "missing"))

    def test_old_mode_only_when_asked(self):
        # No profile is the default (lean): dunctl's dir on PATH, not dun's.
        for env in ({}, {"DUN_PROFILE": "default"}, {"DUN_PROFILE": "lean"}, {"DUN_LEAN": "1"},
                    {"DUN_PROFILE": "lean", "DUN_LEAN": "0"}):
            self.assertFalse(da.old_mode(env), env)
        for env in ({"DUN_PROFILE": " Legacy "}, {"DUN_LEAN": "0"}, {"DUN_LEAN": "off"}):
            self.assertTrue(da.old_mode(env), env)

    def test_arms_run_lean_no_profile_flag(self):
        # Every arm runs lean (the legacy profile was removed 2026-11-30): the
        # harness never sets a profile flag on dun, a run naming no profile is
        # lean, and a legacy baseline arm is a pinned old binary
        # (DUN_HARBOR_BIN) that names the old mode itself.
        here = Path(da.__file__).resolve().parent
        src = Path(da.__file__).read_text()
        run_sh = (here / "run.sh").read_text()

        # Lean by default: a run naming no profile is not in old mode, so dun
        # runs by absolute path with dunctl's dir on PATH (docs/lean.md).
        self.assertFalse(da.old_mode({}))

        # No arm sets a profile flag: dun's one invocation carries no
        # --profile/--lean, the adapter never injects DUN_PROFILE/DUN_LEAN into
        # the arm's env (it forwards only what the arm's own host set), and the
        # sweep script names no profile at all.
        invocations = [ln for ln in src.splitlines() if "--engine --non-interactive" in ln]
        self.assertEqual(len(invocations), 1, "dun_agent.py builds dun's command once")
        self.assertNotRegex(invocations[0], r"--profile|--lean\b")
        self.assertNotRegex(src, r"""env\[['"]DUN_(?:PROFILE|LEAN)['"]""")
        self.assertNotIn("DUN_PROFILE", run_sh)
        self.assertNotIn("DUN_LEAN", run_sh)
        self.assertNotRegex(run_sh, r"--profile|--lean\b")

        # A legacy baseline arm is a pinned old binary, not a profile the
        # harness holds: DUN_HARBOR_BIN picks the dir with the binaries to
        # upload (default: this tree's lean-only one), and only the arm naming
        # DUN_PROFILE=legacy (or DUN_LEAN=0) itself runs the old mode's PATH.
        saved = os.environ.pop("DUN_HARBOR_BIN", None)
        try:
            importlib.reload(da)
            self.assertEqual(da.BIN, here / "bin")
            with tempfile.TemporaryDirectory() as d:
                os.environ["DUN_HARBOR_BIN"] = d
                importlib.reload(da)
                self.assertEqual(da.BIN, Path(d))
            self.assertTrue(da.old_mode({"DUN_PROFILE": "legacy"}))
            self.assertTrue(da.old_mode({"DUN_LEAN": "0"}))
        finally:
            if saved is None:
                os.environ.pop("DUN_HARBOR_BIN", None)
            else:
                os.environ["DUN_HARBOR_BIN"] = saved
            importlib.reload(da)  # module back to its import-time env


if __name__ == "__main__":
    unittest.main()
