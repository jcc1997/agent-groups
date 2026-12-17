#!/usr/bin/env python3
"""OpenCode v2.6.0 `opencode acp` stdio handshake probe (no model call).

Confirms ACP is a long-lived JSON-RPC (NDJSON) server over stdio and prints the
capabilities it advertises. Isolated HOME/XDG; no credentials, no secrets.
Run: python3 test/spike/opencode-persistent/acp_handshake.py
"""
import json
import os
import shutil
import signal
import subprocess
import sys
import time
import fcntl

BASE = os.environ.get("SPIKE_BASE", "/tmp/ag-opencode-persistent-spike")
RUN = os.path.join(BASE, "acp-handshake")
shutil.rmtree(RUN, ignore_errors=True)
for d in ("home", "cfg", "work"):
    os.makedirs(os.path.join(RUN, d), exist_ok=True)

env = {k: v for k, v in os.environ.items()
       if not any(x in k for x in ("KEY", "TOKEN", "SECRET", "AUTH"))}
env.update({
    "HOME": os.path.join(RUN, "home"),
    "XDG_CONFIG_HOME": os.path.join(RUN, "home", ".config"),
    "XDG_DATA_HOME": os.path.join(RUN, "home", ".local", "share"),
    "XDG_STATE_HOME": os.path.join(RUN, "home", ".local", "state"),
    "XDG_CACHE_HOME": os.path.join(RUN, "home", ".cache"),
    "OPENCODE_DISABLE_PROJECT_CONFIG": "1", "OPENCODE_DISABLE_AUTOUPDATE": "1",
    "OPENCODE_CONFIG_DIR": os.path.join(RUN, "cfg"),
    "OPENCODE_CONFIG": os.path.join(RUN, "cfg", "opencode.json"),
})
p = subprocess.Popen(["opencode", "acp"], cwd=os.path.join(RUN, "work"), env=env,
                     stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                     start_new_session=True)
for f in (p.stdout, p.stderr):
    fl = fcntl.fcntl(f.fileno(), fcntl.F_GETFL)
    fcntl.fcntl(f.fileno(), fcntl.F_SETFL, fl | os.O_NONBLOCK)


def drain(timeout):
    buf, end = b"", time.time() + timeout
    while time.time() < end:
        for f in (p.stdout, p.stderr):
            try:
                chunk = os.read(f.fileno(), 65536)
            except BlockingIOError:
                chunk = b""
            if chunk and f is p.stdout:
                buf += chunk
            elif chunk:
                print("stderr:", chunk[:400].decode("utf-8", "replace"))
        time.sleep(0.05)
    return [l for l in buf.split(b"\n") if l.strip()]


init = {"jsonrpc": "2.0", "id": 1, "method": "initialize",
        "params": {"protocolVersion": 1,
                   "clientCapabilities": {"fs": {"readTextFile": True, "writeTextFile": True},
                                          "terminal": True},
                   "clientInfo": {"name": "ag-spike", "version": "0.1"}}}
p.stdin.write((json.dumps(init) + "\n").encode())
p.stdin.flush()
lines = drain(4.0)
ok = False
for line in lines:
    msg = json.loads(line)
    if msg.get("id") == 1 and "result" in msg:
        ok = True
        res = msg["result"]
        print("protocolVersion:", res.get("protocolVersion"))
        print("agentInfo:", json.dumps(res.get("agentInfo")))
        print("agentCapabilities:", json.dumps(res.get("agentCapabilities"), ensure_ascii=False))
        print("_meta:", json.dumps(res.get("_meta"), ensure_ascii=False))
print("ACP initialize handshake:", "OK" if ok else "FAILED", "| server alive:", p.poll() is None)
try:
    os.killpg(os.getpgid(p.pid), signal.SIGTERM)
except Exception:
    pass
sys.exit(0 if ok else 1)
