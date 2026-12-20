#!/usr/bin/env python3
"""Talk to the window's engine: start it, stop it, and wait for a build.

Everything here that reads an answer and decides what shape it is lives in this
file, in Python, where it can be run before it is trusted. The workflow used to
do it in PowerShell, and it cost four runs: a property that was not there threw
an exception, a value that was an array broke arithmetic three lines later, and
the harness gave up on the shape of an answer while the build was still going.

The rules this file holds to:

  * Every field is read with a default. A missing field is a value chosen here,
    not an exception thrown from inside a property access.
  * A body that is not JSON is not a crash. It is an answer that says nothing
    yet, it is remembered, and the timeout prints the last one seen.
  * Absent progress means not ready. The engine only includes `done`/`total`
    once the build knows how many steps it has, so a status without them is an
    early one and the answer is to keep waiting.
  * Only two things end the wait: a stage that says the build is over, or the
    timeout. `building: false` on its own does not, because there is a moment
    between the stop and the build's first line where it is false.
"""

import argparse
import json
import sys
import time
import urllib.error
import urllib.request

# The stages the engine can report, from cmd/onceover/engine.go. Anything not
# here is still waited on rather than treated as an error: a stage added to the
# engine must not stop a run, and a wrong stage must not pass one.
DONE_STAGES = ("done",)
FAILED_STAGES = ("failed", "timed out")


def normalize(text):
    """One answer from /api/status, as a dict of things this file understands.

    Never raises. `problem` says what was wrong with the answer, if anything,
    and `raw` keeps the bytes so a timeout can print what it actually saw.
    """
    state = {
        "ok": False,
        "problem": "",
        "raw": text,
        "recording": None,
        "building": None,
        "stage": "",
        "done": None,
        "total": None,
        "error": "",
        "take": "",
    }
    if text is None or not str(text).strip():
        state["problem"] = "empty body"
        return state
    try:
        body = json.loads(text)
    except json.JSONDecodeError as e:
        state["problem"] = "not JSON: %s" % e
        return state
    if not isinstance(body, dict):
        state["problem"] = "not a JSON object: %s" % type(body).__name__
        return state
    state["ok"] = True
    state["recording"] = body.get("recording")
    state["building"] = body.get("building")
    state["stage"] = str(body.get("stage") or "")
    state["done"] = body.get("done")
    state["total"] = body.get("total")
    state["error"] = str(body.get("error") or "")
    state["take"] = str(body.get("take") or "")
    return state


def decide(state):
    """What to do with one answer: ("wait" | "done" | "failed", note)."""
    if state["error"]:
        return "failed", "the engine reported: %s" % state["error"]
    if state["stage"] in FAILED_STAGES:
        return "failed", "the build stopped at stage %r" % state["stage"]
    if state["stage"] in DONE_STAGES:
        return "done", "the build finished"
    if not state["ok"]:
        return "wait", "the answer says nothing yet (%s)" % state["problem"]
    if state["building"]:
        if state["total"]:
            return "wait", "building: %s, %s of %s" % (state["stage"], state["done"], state["total"])
        return "wait", "building: %s" % state["stage"]
    # Not building, not done, no error: the moment between a stop and the
    # build's first line, or a stage that has not started yet. Wait for one of
    # the two endings rather than calling this the end.
    return "wait", "not building yet (stage %r)" % state["stage"]


def fetch(url, token, timeout=20):
    """One GET, as text. Returns (status_code, text); a connection error is code 0."""
    sep = "&" if "?" in url else "?"
    req = urllib.request.Request("%s%stoken=%s" % (url, sep, token), method="GET")
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return r.status, r.read().decode("utf-8", "replace")
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode("utf-8", "replace")
    except (urllib.error.URLError, OSError) as e:
        return 0, "could not reach %s: %s" % (url, e)


def post(url, token, timeout=60):
    """One POST, as (status_code, text). An HTTP error is a code, not a crash."""
    sep = "&" if "?" in url else "?"
    req = urllib.request.Request("%s%stoken=%s" % (url, sep, token), method="POST", data=b"")
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return r.status, r.read().decode("utf-8", "replace")
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode("utf-8", "replace")
    except (urllib.error.URLError, OSError) as e:
        return 0, "could not reach %s: %s" % (url, e)


def cmd_start(args):
    code, text = post(args.url.rstrip("/") + "/api/session/start", args.token)
    if code != 200:
        print("the engine did not start recording: HTTP %s %s" % (code, text), file=sys.stderr)
        return 1
    print("recording started")
    return 0


def cmd_stop(args):
    code, text = post(args.url.rstrip("/") + "/api/session/stop", args.token)
    state = normalize(text)
    if code != 200 or not state["ok"]:
        print("the engine did not stop the recording: HTTP %s %s" % (code, text), file=sys.stderr)
        return 1
    take = state["take"]
    if not take:
        print("the engine stopped and named no take: %s" % text, file=sys.stderr)
        return 1
    print(take)
    return 0


def cmd_wait(args):
    url = args.url.rstrip("/") + "/api/status"
    began = time.time()
    last = None
    while True:
        elapsed = time.time() - began
        code, text = fetch(url, args.token)
        state = normalize(text)
        last = state
        verdict, note = decide(state)
        if code >= 400:
            note = "HTTP %s, %s" % (code, note)
        if verdict == "done":
            print("done after %.0fs: %s" % (elapsed, note), flush=True)
            return 0
        if verdict == "failed":
            print("failed after %.0fs: %s" % (elapsed, note), file=sys.stderr, flush=True)
            return 1
        # Flushed as it goes: a log read after the fact is the only place these
        # lines are ever seen, and a buffer that empties at exit reorders them.
        print("at %.0fs: %s" % (elapsed, note), flush=True)
        if elapsed >= args.timeout:
            print("the build did not finish in %ss; the last answer was: %s"
                  % (args.timeout, (last["raw"] or "").strip()[:2000]), file=sys.stderr, flush=True)
            return 2
        time.sleep(args.interval)


def cmd_check(args):
    text = sys.stdin.read() if args.body == "-" else open(args.body, encoding="utf-8", errors="replace").read()
    state = normalize(text)
    verdict, note = decide(state)
    print("%s: %s" % (verdict, note))
    return 0


# The inputs the workflow's waiting has to survive. Every one of these is a
# shape a real answer has taken or could take; the expected verdict is what the
# wait must do with it, not what would be convenient.
CASES = [
    ("a build in progress", '{"recording":false,"building":true,"stage":"rendering the clip","done":20,"total":42}', "wait"),
    ("an empty object", '{}', "wait"),
    ("no total yet", '{"recording":false,"building":true,"stage":"starting"}', "wait"),
    ("not JSON at all", '<html><body>500 Internal Server Error</body></html>', "wait"),
    ("an empty body", '', "wait"),
    ("a JSON array, not an object", '[1,2,3]', "wait"),
    ("the moment after a stop", '{"recording":false,"building":false,"stage":"idle"}', "wait"),
    ("finished", '{"recording":false,"building":false,"stage":"done"}', "done"),
    ("failed", '{"recording":false,"building":false,"stage":"failed","error":"ffmpeg died"}', "failed"),
    ("an error with no stage", '{"building":false,"stage":"idle","error":"the capture is empty"}', "failed"),
    ("timed out", '{"building":false,"stage":"timed out","error":"build did not finish"}', "failed"),
]


def cmd_selftest(args):
    bad = 0
    for name, body, want in CASES:
        verdict, note = decide(normalize(body))
        ok = verdict == want
        bad += 0 if ok else 1
        print("%s %-28s -> %-6s %s" % ("ok  " if ok else "WRONG", name, verdict, note))
    print("%d of %d as expected" % (len(CASES) - bad, len(CASES)))
    return 0 if bad == 0 else 1


def main(argv):
    p = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    sub = p.add_subparsers(dest="cmd", required=True)

    s = sub.add_parser("start")
    s.add_argument("--url", required=True)
    s.add_argument("--token", required=True)
    s.set_defaults(fn=cmd_start)

    s = sub.add_parser("stop")
    s.add_argument("--url", required=True)
    s.add_argument("--token", required=True)
    s.set_defaults(fn=cmd_stop)

    s = sub.add_parser("wait")
    s.add_argument("--url", required=True)
    s.add_argument("--token", required=True)
    s.add_argument("--timeout", type=float, default=300)
    s.add_argument("--interval", type=float, default=2)
    s.set_defaults(fn=cmd_wait)

    s = sub.add_parser("check")
    s.add_argument("--body", required=True, help="a file, or - for stdin")
    s.set_defaults(fn=cmd_check)

    s = sub.add_parser("selftest")
    s.set_defaults(fn=cmd_selftest)

    args = p.parse_args(argv)
    return args.fn(args)


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
