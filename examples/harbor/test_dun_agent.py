"""Unit tests for dun_agent's children copy and usage aggregation (no Harbor, no
container): python3 -m unittest examples/harbor/test_dun_agent.py"""
import json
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

    def test_deadline(self):
        task = {"agent": {"timeout_sec": 900}}
        self.assertEqual(da.agent_timeout_sec({"timeout_multiplier": 1.0}, task), 900)
        self.assertEqual(da.agent_timeout_sec({"timeout_multiplier": 1.0, "agent_timeout_multiplier": 2.0}, task), 1800)
        self.assertEqual(da.agent_timeout_sec({"agent": {"override_timeout_sec": 600, "max_timeout_sec": 300},
                                               "timeout_multiplier": 2.0}, task), 600)
        self.assertIsNone(da.agent_timeout_sec({}, {}))
        self.assertEqual(da.deadline_value(900, {}), "840s")
        self.assertEqual(da.deadline_value(40, {}), "20s")
        self.assertIsNone(da.deadline_value(None, {}))
        self.assertIsNone(da.deadline_value(900, {"DUN_DEADLINE": "0"}))
        self.assertEqual(da.deadline_value(900, {"DUN_DEADLINE": "30m"}), "30m")
        # from files: trial_dir/config.json, task_dir/task.toml
        trial = self.root / "trial"
        (trial / "agent").mkdir(parents=True)
        (trial / "config.json").write_text(json.dumps({"timeout_multiplier": 1.0, "agent_timeout_multiplier": 3.0}))
        (self.root / "task" / "environment").mkdir(parents=True)
        (self.root / "task" / "task.toml").write_text("[agent]\ntimeout_sec = 600.0\n")
        env = types.SimpleNamespace(environment_dir=self.root / "task" / "environment")
        self.assertEqual(da.trial_agent_timeout(trial / "agent", env), 1800)
        self.assertIsNone(da.trial_agent_timeout(self.root / "nope" / "agent", env))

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


if __name__ == "__main__":
    unittest.main()
