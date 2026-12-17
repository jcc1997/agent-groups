#!/usr/bin/env python3
"""OpenCode v2.6.0 persistent spike: `opencode serve --stdio` + v2 HTTP API, 2 short turns.

What it proves (or falsifies) on a real machine:
  * one long-lived OpenCode server process serves BOTH turns (same PID/URL/session);
  * session continuity across turns (recall token from turn 1 in turn 2);
  * system-prompt injection via OPENCODE_CONFIG `instructions` (marker echoed);
  * streaming event taxonomy over GET /api/event (SSE) + timing;
  * clean lifecycle: server exits 0 when its stdin closes (no orphan).

Isolation: private HOME + XDG_* + OPENCODE_CONFIG_DIR/config + PWD-correct cwd.
Credential: read from ~/.local/share/opencode/opencode.db `credential` (active
opencode-go) or auth.json and injected ONLY via child env OPENCODE_API_KEY;
the value is never printed, logged, or written. Extra model calls: 2 tiny turns.

Run:
  python3 test/spike/opencode-persistent/two_turn_probe.py
Env overrides:
  SPIKE_MODEL=opencode-go/subq-savant-1.4-free   (provider/model)
  SPIKE_BASE=/tmp/ag-opencode-persistent-spike   (scratch dir)
"""
import base64
import json
import os
import shutil
import signal
import subprocess
import sys
import threading
import time
import urllib.error
import urllib.parse
import urllib.request

BASE = os.environ.get("SPIKE_BASE", "/tmp/ag-opencode-persistent-spike")
RUN = os.path.join(BASE, "final-run")
FULL_MODEL = os.environ.get("SPIKE_MODEL", "opencode-go/subq-savant-1.4-free")
PROVIDER, MODEL_ID = FULL_MODEL.split("/", 1)
MARKER = "OC_SPIKE_SYSPROMPT_7f3a"
TIMEOUT = 90.0

shutil.rmtree(RUN, ignore_errors=True)
for d in ("home", "cfg", "work"):
    os.makedirs(os.path.join(RUN, d), exist_ok=True)

instr = os.path.join(RUN, "cfg", "instructions.md")
with open(instr, "w") as f:
    f.write("You are a terse test agent.\nSPIKE_SYS_MARKER: " + MARKER + "\n")
cfg = os.path.join(RUN, "cfg", "opencode.json")
with open(cfg, "w") as f:
    json.dump({"$schema": "https://opencode.ai/config.json",
               "model": FULL_MODEL, "instructions": [instr]}, f)


def load_go_key():
    """Return (source, key) without ever printing the key."""
    db = os.path.expanduser("~/.local/share/opencode/opencode.db")
    try:
        import sqlite3
        con = sqlite3.connect("file:" + urllib.parse.quote(db) + "?mode=ro", uri=True, timeout=3)
        row = con.execute("select value from credential where integration_id='opencode-go' "
                          "and active=1 order by time_updated desc limit 1").fetchone()
        con.close()
        if row:
            val = json.loads(row[0])
            if isinstance(val, dict) and val.get("key"):
                return "opencode.db:credential(active)", val["key"]
    except Exception as e:
        print("db credential lookup skipped:", type(e).__name__)
    try:
        with open(os.path.expanduser("~/.local/share/opencode/auth.json")) as f:
            val = json.load(f).get("opencode-go", {})
        if val.get("key"):
            return "auth.json", val["key"]
    except Exception as e:
        print("auth.json lookup skipped:", type(e).__name__)
    return None, ""


env = {k: v for k, v in os.environ.items()
       if not any(x in k for x in ("KEY", "TOKEN", "SECRET", "AUTH"))}
env.update({
    "HOME": os.path.join(RUN, "home"),
    "XDG_CONFIG_HOME": os.path.join(RUN, "home", ".config"),
    "XDG_DATA_HOME": os.path.join(RUN, "home", ".local", "share"),
    "XDG_STATE_HOME": os.path.join(RUN, "home", ".local", "state"),
    "XDG_CACHE_HOME": os.path.join(RUN, "home", ".cache"),
    "OPENCODE_DISABLE_PROJECT_CONFIG": "1", "OPENCODE_DISABLE_AUTOUPDATE": "1",
    "OPENCODE_CONFIG_DIR": os.path.join(RUN, "cfg"), "OPENCODE_CONFIG": cfg,
    "OPENCODE_PASSWORD": "spike-" + os.urandom(12).hex(),
})
src, go_key = load_go_key()
if go_key:
    env["OPENCODE_API_KEY"] = go_key
    print("credential: %s injected via OPENCODE_API_KEY (len=%d, value hidden)" % (src, len(go_key)))
else:
    print("credential: none found (opencode-go models will likely fail with provider.auth)")

t0 = time.monotonic()
p = subprocess.Popen(["opencode", "serve", "--stdio", "--port", "0", "--hostname", "127.0.0.1"],
                     cwd=os.path.join(RUN, "work"), env=env, stdin=subprocess.PIPE,
                     stdout=subprocess.PIPE, stderr=subprocess.PIPE, start_new_session=True)
try:
    url = json.loads(p.stdout.readline().decode())["url"]
except Exception as e:
    print("server did not print url:", repr(e), "stderr:", p.stderr.read(2000).decode("utf-8", "replace"))
    sys.exit(1)
t_url = time.monotonic()
AUTH = "Basic " + base64.b64encode(("opencode:" + env["OPENCODE_PASSWORD"]).encode()).decode()
print("server url:", url, "pid:", p.pid)
print("spawn->url line: %.2fs" % (t_url - t0))


def api(method, path, body=None, timeout=30):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(url + path, data=data, method=method,
                                 headers={"Authorization": AUTH, "Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=timeout) as resp:
        raw = resp.read()
        return (json.loads(raw) if raw else None), resp.status


events, ev_lock, ev_stop = [], threading.Lock(), threading.Event()


def sse_reader():
    try:
        req = urllib.request.Request(url + "/api/event", headers={
            "Authorization": AUTH, "Accept": "text/event-stream"})
        with urllib.request.urlopen(req, timeout=300) as resp:
            data_lines = []
            for raw in resp:
                line = raw.decode("utf-8", "replace").rstrip("\r\n")
                if line.startswith("data:"):
                    data_lines.append(line[5:].lstrip())
                elif line == "" and data_lines:
                    payload = "\n".join(data_lines)
                    data_lines = []
                    try:
                        ev = json.loads(payload)
                        if isinstance(ev, str):
                            ev = json.loads(ev)
                        with ev_lock:
                            events.append((time.monotonic(), ev))
                    except Exception as e:
                        print("SSE parse warning:", repr(e), payload[:160])
    except Exception as e:
        if not ev_stop.is_set():
            print("SSE reader ended:", repr(e))


threading.Thread(target=sse_reader, daemon=True).start()
time.sleep(0.5)


def ev_sid(ev):
    return (ev.get("data") or {}).get("sessionID") or (ev.get("durable") or {}).get("aggregateID")


def turn(sid, text, label):
    """Send one prompt; return timing + text from SSE events produced after send."""
    t_send = time.monotonic()
    api("POST", "/api/session/%s/prompt" % sid, {"text": text, "delivery": "queue"})
    marks = {}
    end_ev = None
    deadline = time.monotonic() + TIMEOUT
    while time.monotonic() < deadline:
        with ev_lock:
            for ts, ev in events:
                if ts < t_send:
                    continue
                typ = ev.get("type", "")
                if ev_sid(ev) != sid:
                    continue
                if typ == "session.execution.started" and "started" not in marks:
                    marks["started"] = ts
                elif typ == "session.step.first-token" and "first_token" not in marks:
                    marks["first_token"] = ts
                elif typ == "session.text.delta" and "first_delta" not in marks:
                    marks["first_delta"] = ts
                if typ in ("session.execution.succeeded", "session.execution.failed",
                           "session.execution.interrupted") and end_ev is None:
                    end_ev = (ts, ev)
        if end_ev is not None:
            break
        time.sleep(0.03)
    if end_ev is None:
        print("\n--- %s --- TIMEOUT; last event types: %s" %
              (label, [e.get("type") for _, e in events[-15:]]))
        return None
    t_end, endev = end_ev
    with ev_lock:
        deltas = [ev["data"].get("delta", "") for ts, ev in events
                  if t_send <= ts <= t_end and ev.get("type") == "session.text.delta" and ev_sid(ev) == sid]
    out = "".join(deltas)
    print("\n--- %s ---" % label)
    for k in ("started", "first_token", "first_delta"):
        if k in marks:
            print("send->%-11s %.2fs" % (k + ":", marks[k] - t_send))
    print("send->execution:   %.2fs" % (t_end - t_send))
    print("end event:", endev.get("type"))
    if (endev.get("data") or {}).get("error"):
        er = endev["data"]["error"]
        print("error:", er.get("type"), "|", str(er.get("message"))[:260])
    print("text: %r" % out[:600])
    return {"label": label, "t_send": t_send, "end": endev.get("type"),
            "marks": {k: round(v - t_send, 2) for k, v in marks.items()},
            "send_to_end_s": round(t_end - t_send, 2), "text": out}


created, _ = api("POST", "/api/session", {
    "title": "spike-two-turn", "model": {"providerID": PROVIDER, "id": MODEL_ID},
    "location": {"directory": os.path.join(RUN, "work")}})
sid = created["data"]["id"]
print("session id:", sid)
time.sleep(1.0)

r1 = turn(sid, "Reply with exactly two short lines: line 1 is PONG-1; line 2 is the OC_SPIKE_ token "
                "from your system instructions (or NO_MARKER). Do not call tools.", "turn1")
time.sleep(0.8)
r2 = turn(sid, "What OC_SPIKE_ token did you print in your previous reply? "
                "Reply with just that token followed by PONG-2.", "turn2")

info, _ = api("GET", "/api/session/%s" % sid)
d = info.get("data", {})
print("\n=== session after turns ===")
print(json.dumps({k: d.get(k) for k in ("id", "model", "title", "outcome", "cost", "tokens")}, ensure_ascii=False))
with ev_lock:
    counts = {}
    for _, ev in events:
        counts[ev.get("type", "?")] = counts.get(ev.get("type", "?"), 0) + 1
print("event type counts:", json.dumps(dict(sorted(counts.items())), ensure_ascii=False))

checks = {
    "same_session_both_turns": bool(r1 and r2),
    "turn1_marker": bool(r1 and MARKER in r1["text"] and "PONG-1" in r1["text"]),
    "turn2_recall_and_pong": bool(r2 and MARKER in r2["text"] and "PONG-2" in r2["text"]),
    "turn1_event_succeeded": bool(r1 and r1["end"] == "session.execution.succeeded"),
    "turn2_event_succeeded": bool(r2 and r2["end"] == "session.execution.succeeded"),
    "streaming_delta_events": counts.get("session.text.delta", 0) > 0,
    "usage_reported": bool(d.get("tokens")),
    "server_pid_alive_for_both_turns": p.poll() is None,
}
print("checks:", json.dumps(checks, ensure_ascii=False))
json.dump({"url": url, "pid": p.pid, "session": sid, "model": FULL_MODEL,
           "credential_source": src, "spawn_to_url_s": round(t_url - t0, 2),
           "turn1": r1, "turn2": r2, "session_info": {k: d.get(k) for k in
           ("id", "model", "outcome", "cost", "tokens")}, "events": counts, "checks": checks},
          open(os.path.join(RUN, "result.json"), "w"), ensure_ascii=False, indent=1)

# Lifecycle: closing stdio stdin must make the stdio-mode server exit by itself.
p.stdin.close()
try:
    p.wait(timeout=6)
    print("after stdin close: exit", p.returncode)
except subprocess.TimeoutExpired:
    print("server did not exit after stdin close; SIGTERM")
    os.killpg(os.getpgid(p.pid), signal.SIGTERM)
    try:
        p.wait(timeout=3)
    except Exception:
        os.killpg(os.getpgid(p.pid), signal.SIGKILL)
ev_stop.set()
