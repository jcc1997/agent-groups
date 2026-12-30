"""Run with python3 scripts/test-check-job.py. No real build or Hub required."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import time
import unittest


class CheckJob(unittest.TestCase):
    def test_launcher_exits_before_results(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            scripts = root / "scripts"
            scripts.mkdir()
            runner = scripts / "check-job.py"
            shutil.copy(Path(__file__).with_name(runner.name), runner)
            shutil.copy(Path(__file__).with_name("heavy-gate.sh"), scripts / "heavy-gate.sh")
            gate_dir = root / "gate"
            env = dict(os.environ, AG_HEAVY_GATE_DIR=str(gate_dir))
            (root / "Makefile").write_text(
                "check:\n\t@echo started; for i in 1 2 3 4 5; do test -f ready && exit 0; sleep 1; done; exit 1\n"
                "test-web:\n\t@false\n"
            )
            for target, state in [("check", "passed"), ("test-web", "failed")]:
                job = Path(subprocess.check_output(
                    [sys.executable, runner, target], text=True, timeout=5, env=env
                ).strip())
                result = job / "result.json"
                if target == "check":
                    self.assertFalse(result.exists())
                    (root / "ready").touch()
                for _ in range(100):
                    if result.exists():
                        break
                    time.sleep(.05)
                data = json.loads(result.read_text())
                self.assertEqual(data["state"], state)
                self.assertEqual(data["exit"] == 0, state == "passed")
                self.assertTrue((job / "output.log").read_text())
            # check-job routes through heavy-gate.sh (the gate lockfile was created).
            self.assertTrue((gate_dir / "heavy.lock").exists())


if __name__ == "__main__":
    unittest.main()
