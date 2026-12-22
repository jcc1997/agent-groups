"""Run with python3 scripts/test-check-job.py. No real build or Hub required."""
import json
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
            (root / "Makefile").write_text(
                "check:\n\t@echo started; for i in 1 2 3 4 5; do test -f ready && exit 0; sleep 1; done; exit 1\n"
                "test-web:\n\t@false\n"
            )
            for target, state in [("check", "passed"), ("test-web", "failed")]:
                job = Path(subprocess.check_output(
                    [sys.executable, runner, target], text=True, timeout=5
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


if __name__ == "__main__":
    unittest.main()
