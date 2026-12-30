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
GATE = ROOT / "scripts" / "heavy-gate.sh"


def record(path, result):
    tmp = path.with_suffix(".tmp")
    tmp.write_text(json.dumps(result) + "\n")
    tmp.replace(path)


def gate_command(target, no_wait=False, max_wait=None):
    """Heavy make targets run under the machine-wide heavy-check gate."""
    owner = os.environ.get("AG_AGENT_ID") or f"check-job-{os.getpid()}"
    command = ["bash", str(GATE), "run", "--owner", owner, "--label", target]
    if no_wait:
        command.append("--no-wait")
    if max_wait is not None:
        command += ["--max-wait", str(max_wait)]
    command += ["--", "make", target]
    return command


def run(job, target, no_wait=False, max_wait=None):
    revision = subprocess.run(
        ["git", "rev-parse", "HEAD"], cwd=ROOT, stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL, text=True,
    ).stdout.strip()
    result = {"head": revision, "target": target, "pid": os.getpid(), "state": "running"}
    record(job / "started.json", result)
    try:
        code = subprocess.call(gate_command(target, no_wait, max_wait), cwd=ROOT)
        result.update(state="passed" if code == 0 else "failed", exit=code)
    except OSError as error:
        result.update(state="failed", error=str(error), exit=1)
    record(job / "result.json", result)
    return result["exit"]


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("target", choices=["check", "e2e", "verify", "test-web"])
    parser.add_argument("--no-wait", action="store_true", help="reject instead of queueing when the gate is busy")
    parser.add_argument("--max-wait", type=int, help="max seconds to wait for the gate (default 1800)")
    parser.add_argument("--worker", help=argparse.SUPPRESS)
    args = parser.parse_args()
    if args.worker:
        if Path(args.worker).name != args.worker or not args.worker.startswith("job-"):
            parser.error("invalid job")
        sys.exit(run(JOBS / args.worker, args.target, args.no_wait, args.max_wait))
    JOBS.mkdir(parents=True, exist_ok=True)
    directory = Path(tempfile.mkdtemp(prefix="job-", dir=JOBS))
    worker = [sys.executable, str(Path(__file__).resolve()), args.target, "--worker", directory.name]
    if args.no_wait:
        worker.append("--no-wait")
    if args.max_wait is not None:
        worker += ["--max-wait", str(args.max_wait)]
    with (directory / "output.log").open("wb") as log:
        subprocess.Popen(
            worker,
            stdin=subprocess.DEVNULL, stdout=log, stderr=subprocess.STDOUT,
            start_new_session=True,
        )
    print(directory)
