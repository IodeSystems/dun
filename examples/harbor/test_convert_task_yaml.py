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


if __name__ == "__main__":
    unittest.main()
