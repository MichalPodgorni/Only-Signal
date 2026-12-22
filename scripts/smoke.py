#!/usr/bin/env python3
"""Takes the finished program through a whole first setup: registering, pairing,
commands, a crash of signal-cli and a restart. signal-cli is replaced by a stand-in,
so nobody is contacted, and everything is kept in a temporary folder.

Usage: smoke.py ./only-signal"""
import json, os, signal, socket, subprocess, sys, tempfile, time, urllib.error, urllib.request
FAKE = r'''#!/usr/bin/env python3
# Stand-in for signal-cli: same protocol, contacts nobody.
import json, os, sys, threading
here = os.path.dirname(os.path.abspath(__file__)); reg = here + "/registered"; lock = threading.Lock()
if "jsonRpc" not in sys.argv: print("signal-cli 0.14.11"); sys.exit(0)
def out(o):
    with lock: sys.stdout.write(json.dumps(o) + "\n"); sys.stdout.flush()
def inject():
    while True:
        with open(here + "/inject") as f:
            for line in f:
                if line.strip() == "crash": os._exit(1)
                out(json.loads(line))
threading.Thread(target=inject, daemon=True).start()
# Like signal-cli, it looks for its accounts only when it starts, leaves them out if
# there is no internet, and first hands over what came in while it was off.
away = os.path.exists(here + "/offline")
if not away and os.path.exists(here + "/missed"):
    with open(here + "/missed") as f: out(json.load(f))
    os.remove(here + "/missed")
ts = 1000
for line in sys.stdin:
    m = json.loads(line); p = m.get("params") or {}; ts += 1; res, err = {}, None
    with open(here + "/calls", "a") as f: f.write(json.dumps({"method": m["method"], "params": p}) + "\n")
    if m["method"] == "listAccounts": res = [{"number": "+48500000000", "aci": "bot"}] if os.path.exists(reg) and not away else []
    elif m["method"] == "register" and not p.get("captcha"): err = {"code": -1, "message": "Captcha required for verification, use --captcha CAPTCHA\nTo get the token, go to https://signalcaptchas.org"}
    elif m["method"] == "verify": open(reg, "w").close()
    elif m["method"] == "send": res = {"timestamp": ts, "results": [{"type": "SUCCESS"}]}
    out({"jsonrpc": "2.0", "id": m["id"], **({"error": err} if err else {"result": res})})
'''
tmp = tempfile.TemporaryDirectory(prefix="only-signal-smoke-"); T = tmp.name
with socket.socket() as s: s.bind(("127.0.0.1", 0)); PORT = s.getsockname()[1]
B = f"http://127.0.0.1:{PORT}"
os.mkdir(T + "/data", 0o700); os.mkfifo(T + "/inject"); open(T + "/calls", "w").close()
with open(T + "/signal-cli", "w") as f: f.write(FAKE)
os.chmod(T + "/signal-cli", 0o755)
with open(T + "/config.yaml", "w") as f: f.write(f"networks: [whatsapp, messenger, instagram, telegram, discord]\ntelegram_api_id: 1\ntelegram_api_hash: made up\nsignal_cli: {T}/signal-cli\nlisten: 127.0.0.1:{PORT}\n")
PROG = [os.path.abspath(sys.argv[1]), "--config", T + "/config.yaml", "--data", T + "/data"]
bad = 0
def ok(name, good, info=""):
    global bad; bad += not good; print("ok  " if good else "BAD ", name, "" if good else info, flush=True)
def api(method, path, body=None, token="", host=None):
    h = {"Content-Type": "application/json", "Authorization": "Bearer " + token}
    if host: h["Host"] = host
    r = urllib.request.Request(B + path, None if method == "GET" else json.dumps(body or {}).encode(), h, method=method)
    try:
        with urllib.request.urlopen(r, timeout=10) as f: return f.status, json.load(f)
    except urllib.error.HTTPError as e:
        raw = e.read()
        try: return e.code, json.loads(raw)
        except ValueError: return e.code, {"error": raw.decode()}
def until(what, fn, limit=30):
    end = time.monotonic() + limit
    while time.monotonic() < end:
        try:
            if v := fn(): return v
        except OSError: pass
        time.sleep(0.02)
    ok(what, False, "timed out"); raise SystemExit(1)
def sends(): return [c["params"] for c in map(json.loads, open(T + "/calls").read().splitlines()) if c["method"] == "send"]
def say(who, text, to="/inject"):
    say.ts += 1
    with open(T + to, "w") as f: f.write(json.dumps({"jsonrpc": "2.0", "method": "receive", "params": {"account": "+48500000000", "envelope": {"sourceUuid": who, "timestamp": say.ts, "dataMessage": {"timestamp": say.ts, "message": text}}}}) + "\n")
say.ts = 5000
def asked(): return open(T + "/calls").read().count('"listAccounts"')
def answer(text):
    n = len(sends()); say("me", text); return until("answer to " + text, lambda: sends()[n:])[0]
def start():
    p = subprocess.Popen([*PROG, "run"], stderr=open(T + "/log", "a")); procs.append(p); return p
def login():
    link = until("panel link", lambda: subprocess.run([*PROG, "url"], capture_output=True, text=True).stdout.strip())
    code = link.split("#")[1]; s, r = api("POST", "/api/session", {"code": code}); ok("panel opens", s == 200, r)
    ok("its link works only once", api("POST", "/api/session", {"code": code})[0] == 401); return r["token"]
procs = []
try:
    p = start(); tok = login(); state = lambda: api("GET", "/api/state", token=tok)[1]
    ok("no password, no access", api("GET", "/api/state")[0] == 401)
    ok("foreign host name refused", api("GET", "/api/state", token=tok, host="evil.example")[0] == 403)
    ok("starts without an account", not state()["hasAccount"])
    s, r = api("POST", "/api/signal/register", {"number": "12"}, tok); ok("bad number explained", s == 422, r); print("      ", r)
    s, r = api("POST", "/api/signal/register", {"number": "+48 500 000 000"}, tok); ok("captcha asked for", s == 422 and "Solve it" in r["error"] and "--captcha" not in r["error"], r); print("      ", r)
    s, r = api("POST", "/api/signal/register", {"number": "+48 500 000 000", "captcha": "signalcaptcha://x"}, tok); ok("registers", s == 200, r)
    s, r = api("POST", "/api/signal/verify", {"number": "+48 500 000 000", "code": "123-456"}, tok); ok("SMS code accepted", s == 200, r)
    code = until("pairing code", lambda: state().get("pairCode")); ok("shows a pairing code", len(code) == 8)
    say("stranger", "WRONGONE"); say("stranger", "status")
    say("me", code); until("pairing", lambda: state()["paired"]); ok("pairs with the right code", True)
    until("greeting", sends); ok("a stranger never gets an answer", all(x["recipient"] == ["me"] for x in sends()), sends())
    a = answer("status"); ok("answers status, and every network starts", a["message"].count(": not connected") == 5, a)
    q = subprocess.run(["ss", "-tnpH", "not dst 127.0.0.1"], capture_output=True, text=True); ok("contacts nobody", f"pid={p.pid}," not in q.stdout, q)
    a = answer("show"); ok("answers show", "No chat is hidden" in a["message"], a)
    a = answer("find anna"); ok("find explains what is missing", "No network is connected" in a["message"], a)
    n = len(sends()); q = subprocess.run([*PROG, "tell", "Backup", "done"], capture_output=True, text=True)
    ok("tell sends you a text", q.returncode == 0 and [(x["recipient"], x["message"]) for x in sends()[n:]] == [(["me"], "Backup done")], (q, sends()[n:]))
    s, r = api("POST", "/api/language", {"language": "pl"}, tok); a = answer("czaty"); q = subprocess.run([*PROG, "status"], capture_output=True, text=True)
    ok("speaks Polish when told to", s == 200 and "Nie ma jeszcze" in a["message"] and "WhatsApp: nie po" in q.stdout, (r, a, q))
    s, r = api("POST", "/api/language", {"language": "en"}, tok); a = answer("czaty"); ok("and English again", s == 200 and "Send these to me" in a["message"], (r, a))
    n = len(sends()); say("stranger", "status"); a = answer("chats"); ok("strangers stay ignored after pairing", "No chats yet" in a["message"] and len(sends()) == n + 1, sends()[n:])
    q = subprocess.run([*PROG, "run"], capture_output=True, text=True, timeout=30); ok("a second copy refuses to start", q.returncode == 1, q); ok("the first one still works", state()["paired"])
    v = subprocess.run([*PROG, "status"], capture_output=True, text=True); ok("status leaves out the number", "48500" not in v.stdout + v.stderr, v); print("      ", v.stdout.strip().replace("\n", " | "), "exit", v.returncode)
    c = asked()
    with open(T + "/inject", "w") as f: f.write("crash\n")
    until("signal-cli comes back", lambda: asked() > c)
    a = answer("status"); ok("works again after signal-cli crashed", "WhatsApp" in a["message"], a)
    p.send_signal(signal.SIGTERM); ok("stops cleanly", p.wait(30) == 0, p.returncode)
    p = start(); tok = login(); until("account known", lambda: state()["hasAccount"]); ok("still paired after a restart", state()["paired"])
    a = answer("status"); ok("answers after a restart", "WhatsApp" in a["message"], a)
    p.send_signal(signal.SIGTERM); ok("stops cleanly again", p.wait(30) == 0, p.returncode)
    # The computer starts before its internet connection works.
    open(T + "/offline", "w").close(); c = asked(); p = start(); tok = login(); until("a first look for the account", lambda: asked() > c)
    v = until("status without internet", lambda: (lambda v: v if "internet" in v.stdout or "not set up" in v.stdout else None)(subprocess.run([*PROG, "status"], capture_output=True, text=True)))
    ok("no internet isn't mistaken for not set up", "internet" in v.stdout and "not set up" not in v.stdout, v); print("      ", v.stdout.strip().split("\n")[0])
    n = len(sends()); say("me", "status", to="/missed"); os.remove(T + "/offline")
    until("the account comes back by itself", lambda: state()["paired"] and not state().get("accountAway"), 60)
    until("answer to a message from before that", lambda: sends()[n:]); ok("works by itself once the internet is back", "WhatsApp" in sends()[n]["message"], sends()[n:])
    p.send_signal(signal.SIGTERM); ok("stops cleanly after that", p.wait(30) == 0, p.returncode)
    log = open(T + "/log").read()
    ok("the crash is in the log", "signal-cli stopped, restarting" in log, log); ok("the log has no colour codes", "\x1b" not in log, log)
    ok("the log has no number, code or text", not any(x in log for x in ("48500", "find anna", code)), log)
    open_files = [f for d, _, fs in os.walk(T + "/data") for f in fs if os.stat(os.path.join(d, f)).st_mode & 0o077]
    ok("other users can't read its files", not open_files, open_files)
finally:
    for p in procs:
        if p.poll() is None: p.terminate(); p.wait(30)
sys.exit(bool(bad))
