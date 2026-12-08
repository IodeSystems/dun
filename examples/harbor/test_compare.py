"""Unit tests for compare.py on synthetic job dirs (no Harbor):
python3 -I examples/harbor/test_compare.py"""
import contextlib
import io
import json
import sys
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import compare  # noqa: E402

REQUEST = '{"type":"request","phase":"done"}\n'


class T(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.jobs = Path(self.tmp.name)
        self.addCleanup(self.tmp.cleanup)
        self.n = 0

    def trial(self, job, task, reward=None, exc=None, rc=0, stderr="", finished=True,
              sub="all-n8", tin=1000, tout=100, secs=60, usd=0.01, reward_file=False):
        self.n += 1
        base = self.jobs / job / sub if sub else self.jobs / job
        d = base / f"{task}__r{self.n}"
        (d / "agent").mkdir(parents=True)
        (d / "verifier").mkdir()
        r = {
            "task_name": f"terminal-bench/{task}",
            "agent_info": {"name": "dun"},
            "exception_info": {"exception_type": exc} if exc else None,
            "verifier_result": None if reward is None or reward_file else {"rewards": {"reward": reward}},
            "finished_at": "2026-12-08T00:10:00Z" if finished else None,
            "agent_result": {"n_input_tokens": tin, "n_cache_tokens": tin // 2, "n_output_tokens": tout},
            "agent_execution": {"started_at": "2026-12-08T00:00:00Z",
                                "finished_at": f"2026-12-08T00:{secs // 60:02d}:00Z"},
        }
        (d / "result.json").write_text(json.dumps(r))
        if reward_file and reward is not None:
            (d / "verifier" / "reward.txt").write_text(f"{int(reward)}\n")
        (d / "agent" / "dun.jsonl").write_text(REQUEST)
        (d / "agent" / "dun.stderr").write_text(f"{stderr}\ndun exit {rc}\n")
        (d / "agent" / "cost.json").write_text(json.dumps({"cost_usd": usd}))
        return d

    def run_main(self, *args):
        buf = io.StringIO()
        with contextlib.redirect_stdout(buf), contextlib.redirect_stderr(io.StringIO()):
            rc = compare.main(["--jobs", str(self.jobs), *args])
        return rc, buf.getvalue()

    def test_read_trial_reasons(self):
        cases = [
            ("pass", dict(reward=1.0), {"passed": 1}),
            ("fail", dict(reward=0.0), {"passed": 0}),
            ("reward.txt only", dict(reward=1.0, reward_file=True), {"passed": 1}),
            ("timeout, no reward", dict(exc="AgentTimeoutError"), {"passed": 0}),
            ("paused fail", dict(reward=0.0, stderr="HTTP 429 backpressure"), {"excluded": "server pause"}),
            ("retry budget", dict(reward=0.0, stderr="retry budget exhausted"), {"excluded": "server pause"}),
            ("paused pass kept", dict(reward=1.0, stderr="429 backpressure"), {"passed": 1}),
            ("unfinished", dict(finished=False), {"excluded": "unfinished"}),
            ("no reward", dict(), {"excluded": "no reward"}),
            ("endpoint", dict(exc="NonZeroAgentExitCodeError", rc=3),
             {"excluded": "stop: dun exit 3: the model endpoint failed"}),
            ("dun error", dict(exc="NonZeroAgentExitCodeError", rc=1), {"excluded": "dun-error: dun exit 1"}),
        ]
        for what, kw, want in cases:
            with self.subTest(what):
                got = compare.read_trial(self.trial("j", "t", **kw))
                for k, v in want.items():
                    self.assertEqual(got.get(k), v, got)

    def test_layouts_and_prefix(self):
        self.trial("j1", "harbor-tasks-alpha", reward=1.0, sub=None)  # per-task job, no subdir
        self.trial("j2", "alpha", reward=0.0)
        rows, dirs = compare.read_arm(self.jobs, "j1,j2")
        self.assertEqual(len(dirs), 2)
        self.assertEqual(compare.per_task(compare.scored(rows)), {"alpha": (1, 2)})

    def test_sign_test(self):
        self.assertEqual(compare.sign_test(0, 0), 1.0)
        self.assertAlmostEqual(compare.sign_test(7, 0), 2 / 128)
        self.assertAlmostEqual(compare.sign_test(0, 6), 2 / 64)
        self.assertAlmostEqual(compare.sign_test(3, 3), 1.0)
        self.assertAlmostEqual(compare.sign_test(1, 4), 2 * (1 + 5) / 32)

    def test_bootstrap_seeded_and_paired(self):
        a = {"x": (3, 3), "y": (0, 3), "z": (1, 3)}
        b = {"x": (3, 3), "y": (3, 3), "z": (2, 3)}
        r1 = compare.bootstrap(a, b, seed=1, n=2000)
        self.assertEqual(r1, compare.bootstrap(a, b, seed=1, n=2000))
        diff, lo, hi = r1
        self.assertAlmostEqual(diff, 4 / 9)
        self.assertLessEqual(lo, diff)
        self.assertGreaterEqual(hi, diff)
        self.assertGreaterEqual(lo, 0.0)  # b never loses a task
        # Identical arms: every resample's difference is 0.
        self.assertEqual(compare.bootstrap(a, a, seed=3, n=500), (0.0, 0.0, 0.0))

    def build_ab(self):
        for t in ["t1", "t2", "t3", "t4", "t5", "t6"]:
            for _ in range(3):
                self.trial("on-1", t, reward=1.0)
                self.trial("off-1", t, reward=0.0)
        self.trial("off-1", "t1", reward=0.0, stderr="429 backpressure")
        self.trial("on-1", "only-on", reward=1.0)

    def test_main_clear_difference(self):
        self.build_ab()
        rc, out = self.run_main("--cost", "on=on-*", "off=off-*")
        self.assertEqual(rc, 0)
        self.assertIn("19/19 100.0%", out)
        self.assertIn("0/18   0.0%", out)
        self.assertIn("excluded 1: server pause", out)
        self.assertIn("not in both (left out): only-on", out)
        self.assertIn("difference off - on: -100.0%", out)
        self.assertIn("the interval excludes 0: on is better", out)
        self.assertIn("per-task wins: off 0, on 6, ties 0; exact sign test p = 0.031", out)
        self.assertIn("no passes", out)  # off's cost row

    def test_main_interval_includes_zero(self):
        for t, (pa, pb) in {"t1": (1, 0), "t2": (0, 1), "t3": (2, 2)}.items():
            for i in range(3):
                self.trial("a", t, reward=float(i < pa))
                self.trial("b", t, reward=float(i < pb))
        rc, out = self.run_main("--seed", "7", "A=a", "B=b")
        self.assertEqual(rc, 0)
        self.assertIn("seed 7", out)
        self.assertIn("the interval includes 0: these runs do not show a difference", out)
        self.assertIn("exact sign test p = 1.000", out)

    def test_exclude_file_and_list(self):
        self.build_ab()
        f = self.jobs / "held-out.txt"
        f.write_text("t1\nharbor-tasks-t2\n")
        rc, out = self.run_main("--exclude", str(f), "--exclude", "t3", "on=on-*", "off=off-*")
        self.assertEqual(rc, 0)
        self.assertIn("excluded tasks: t1, t2, t3", out)
        self.assertIn("paired: off vs on (without excluded tasks)", out)
        self.assertIn("on 3 common tasks", out)  # t4..t6

    def test_bad_arm(self):
        self.assertEqual(self.run_main("noequals")[0], 2)
        self.assertEqual(self.run_main("x=nothing-*")[0], 2)


if __name__ == "__main__":
    unittest.main()
