"""Unit tests for trials.py, run.sh's reading of a job's trials (no Harbor):
python3 -m unittest examples/harbor/test_trials.py"""
import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import trials  # noqa: E402

REQUEST = '{"type":"request","phase":"done"}\n'


class T(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.out = Path(self.tmp.name)
        self.addCleanup(self.tmp.cleanup)

    def trial(self, job, name, exc=None, rc=None, reqs=1, said="dun: the run's last turn failed"):
        d = self.out / job / f"{name}__abc"
        (d / "agent").mkdir(parents=True)
        info = {"exception_type": exc} if exc else None
        (d / "result.json").write_text(json.dumps({"exception_info": info}))
        (d / "agent" / "dun.jsonl").write_text(REQUEST * reqs)
        if rc is not None:
            (d / "agent" / "dun.stderr").write_text(f"{said}\ndun exit {rc}\n")
        return d

    def test_classify(self):
        cases = [
            ("finished", dict(rc=0), "ok"),
            ("harbor timeout", dict(exc="AgentTimeoutError"), "ok"),
            ("dun error", dict(exc="NonZeroAgentExitCodeError", rc=1), "dun-error"),
            ("dun killed", dict(exc="NonZeroAgentExitCodeError", rc=143), "dun-error"),
            ("dead endpoint", dict(exc="NonZeroAgentExitCodeError", rc=3), "stop"),
            ("no exit line", dict(exc="NonZeroAgentExitCodeError"), "stop"),
            ("broken shim", dict(exc="RewardFileNotFoundError", rc=0), "stop"),
            ("no request", dict(rc=0, reqs=0), "stop"),
            # A dun error before any request would repeat on every trial.
            ("dun error, no request", dict(exc="NonZeroAgentExitCodeError", rc=1, reqs=0), "stop"),
        ]
        for i, (what, kw, want) in enumerate(cases):
            with self.subTest(what):
                kind, why = trials.classify(self.trial("j", f"t{i}", **kw), "dun")
                self.assertEqual(kind, want, why)

    def test_why_names_the_exit(self):
        d = self.trial("j", "t", exc="NonZeroAgentExitCodeError", rc=3, said="dun: the model endpoint failed")
        self.assertEqual(trials.classify(d, "dun"),
                         ("stop", "dun exit 3: the model endpoint failed (dun: the model endpoint failed)"))
        d = self.trial("j", "u", exc="NonZeroAgentExitCodeError", rc=1)
        self.assertEqual(trials.classify(d, "dun"),
                         ("dun-error", "dun exit 1 (dun: the run's last turn failed)"))

    def test_other_agent_nonzero_stops(self):
        # pi's exit status carries no dun exit line: any exception stops.
        d = self.trial("j", "t", exc="NonZeroAgentExitCodeError", rc=1, reqs=0)
        self.assertEqual(trials.classify(d, "pi")[0], "stop")
        d = self.trial("j", "u", reqs=0)
        self.assertEqual(trials.classify(d, "pi")[0], "ok")

    def test_check_and_dun_errors(self):
        self.trial("a", "t1", rc=0)
        self.trial("a", "t2", exc="NonZeroAgentExitCodeError", rc=1)
        self.trial("b", "t3", exc="NonZeroAgentExitCodeError", rc=1)
        self.assertEqual(trials.check(self.out / "a", "dun"), "")
        self.assertEqual(trials.dun_errors(self.out), [
            "a/t2__abc: dun exit 1 (dun: the run's last turn failed)",
            "b/t3__abc: dun exit 1 (dun: the run's last turn failed)",
        ])
        self.trial("b", "t4", exc="NonZeroAgentExitCodeError", rc=3)
        self.assertTrue(trials.check(self.out / "b", "dun").startswith("t4__abc: dun exit 3"))

    def test_cli(self):
        self.trial("a", "t1", exc="NonZeroAgentExitCodeError", rc=1)
        run = lambda *a: subprocess.run([sys.executable, str(HERE / "trials.py"), *a],
                                        capture_output=True, text=True)
        r = run("check", str(self.out / "a"), "dun")
        self.assertEqual((r.returncode, r.stdout), (0, ""))
        r = run("dun-errors", str(self.out))
        self.assertEqual(r.stdout, "a/t1__abc: dun exit 1 (dun: the run's last turn failed)\n")
        self.assertEqual(run("bogus").returncode, 2)


if __name__ == "__main__":
    unittest.main()
