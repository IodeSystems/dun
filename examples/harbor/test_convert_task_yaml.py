"""Unit tests for convert_task_yaml (no Harbor, no container):
python3 -m unittest examples/harbor/test_convert_task_yaml.py"""
import subprocess
import sys
import tempfile
import tomllib
import unittest
from pathlib import Path

CONVERT = Path(__file__).resolve().parent / "convert_task_yaml.py"


class T(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.src = Path(self.tmp.name) / "src" / "extract-elf"
        (self.src / "tests").mkdir(parents=True)
        (self.src / "tests" / "test_outputs.py").write_text("def test_x(): pass\n")
        (self.src / "run-tests.sh").write_text("#!/bin/bash\nuv run pytest $TEST_DIR/test_outputs.py\n")
        self.out = Path(self.tmp.name) / "out"
        self.out.mkdir()

    def convert(self, yaml_text):
        (self.src / "task.yaml").write_text(yaml_text)
        subprocess.run([sys.executable, str(CONVERT), str(self.src), str(self.out / "task.toml")],
                       check=True, capture_output=True)
        return tomllib.loads((self.out / "task.toml").read_text())

    def test_timeouts_carried(self):
        # i_1m929996d235ar31x3z295 (2026-12-07): the converter dropped the
        # task's timeouts, so harbor ran the agent with none (AgentConfig
        # timeout_sec None) and the verifier at its 600 s default.
        cfg = self.convert("instruction: do it\nmax_agent_timeout_sec: 900.0\nmax_test_timeout_sec: 180.0\n")
        self.assertEqual(cfg["agent"]["timeout_sec"], 900.0)
        self.assertEqual(cfg["verifier"]["timeout_sec"], 180.0)
        self.assertEqual(cfg["task"]["name"], "tb2-1/extract-elf")

    def test_no_timeouts_no_sections(self):
        cfg = self.convert("instruction: do it\n")
        self.assertNotIn("timeout_sec", cfg.get("agent", {}))
        self.assertNotIn("timeout_sec", cfg.get("verifier", {}))

    def test_shim_runs_tests_from_tests_dir(self):
        # Harbor copies only tests/ into the container: run-tests.sh rides in
        # it, and the shim runs it from there, not from ../ (//run-tests.sh,
        # 2026-11-23..12-04, fixed in d49ff536).
        self.convert("instruction: do it\n")
        shim = (self.out / "tests" / "test.sh").read_text()
        self.assertIn('bash "$TEST_DIR/run-tests.sh"', shim)
        self.assertNotIn("/../run-tests.sh", shim)
        self.assertTrue((self.out / "tests" / "run-tests.sh").exists())

    def run_shim_alone(self, run_tests):
        """Converts, copies tests/ ALONE to a fresh dir (as harbor puts it at
        /tests), and runs the shim there with its reward path moved into the
        temp dir. run_tests replaces run-tests.sh; None removes it. Returns
        (exit code, reward text or None, the tests dir)."""
        self.convert("instruction: do it\n")
        tests = Path(self.tmp.name) / "container" / "tests"
        tests.parent.mkdir()
        subprocess.run(["cp", "-r", str(self.out / "tests"), str(tests)], check=True)
        if run_tests is None:
            (tests / "run-tests.sh").unlink()
        else:
            (tests / "run-tests.sh").write_text(run_tests)
        logs = Path(self.tmp.name) / "logs" / "verifier"
        shim = (tests / "test.sh").read_text().replace("/logs/verifier", str(logs))
        (tests / "test.sh").write_text(shim)
        p = subprocess.run(["bash", str(tests / "test.sh")], capture_output=True, text=True)
        reward = logs / "reward.txt"
        return p.returncode, reward.read_text().strip() if reward.exists() else None, tests

    def test_shim_runs_with_only_tests_dir(self):
        # The 2026-11-23..12-04 shim ran //run-tests.sh here and scored 0.0.
        rc, reward, tests = self.run_shim_alone('echo "$TEST_DIR" > "$TEST_DIR/ran"\nexit 0\n')
        self.assertEqual(rc, 0)
        self.assertEqual(reward, "1.0")
        self.assertEqual((tests / "ran").read_text().strip(), str(tests.resolve()))

    def test_shim_failing_tests_score_zero(self):
        rc, reward, _ = self.run_shim_alone("exit 1\n")
        self.assertEqual((rc, reward), (0, "0.0"))

    def test_shim_without_run_tests_writes_no_reward(self):
        # A missing run-tests.sh is the harness's failure: no reward, so the
        # trial is RewardFileNotFoundError, not a silent 0.0.
        rc, reward, _ = self.run_shim_alone(None)
        self.assertEqual((rc, reward), (1, None))


if __name__ == "__main__":
    unittest.main()
