"""Run a local Make gate across short agent turns. Requires Python 3 on POSIX."""
import argparse
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]
JOBS = ROOT / ".dev" / "checks"


def record(path, result):
    tmp = path.with_suffix(".tmp")
    tmp.write_text(json.dumps(result) + "\n")
    tmp.replace(path)


def run(job, target):
    revision = subprocess.run(
        ["git", "rev-parse", "HEAD"], cwd=ROOT, stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL, text=True,
    ).stdout.strip()
    result = {"head": revision, "target": target, "pid": os.getpid(), "state": "running"}
    record(job / "started.json", result)
    try:
        code = subprocess.call(["make", target], cwd=ROOT)
        result.update(state="passed" if code == 0 else "failed", exit=code)
    except OSError as error:
        result.update(state="failed", error=str(error), exit=1)
    record(job / "result.json", result)
    return result["exit"]


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("target", choices=["check", "e2e", "verify", "test-web"])
    parser.add_argument("--worker", help=argparse.SUPPRESS)
    args = parser.parse_args()
    if args.worker:
        if Path(args.worker).name != args.worker or not args.worker.startswith("job-"):
            parser.error("invalid job")
        sys.exit(run(JOBS / args.worker, args.target))
    JOBS.mkdir(parents=True, exist_ok=True)
    directory = Path(tempfile.mkdtemp(prefix="job-", dir=JOBS))
    with (directory / "output.log").open("wb") as log:
        subprocess.Popen(
            [sys.executable, str(Path(__file__).resolve()), args.target, "--worker", directory.name],
            stdin=subprocess.DEVNULL, stdout=log, stderr=subprocess.STDOUT,
            start_new_session=True,
        )
    print(directory)
