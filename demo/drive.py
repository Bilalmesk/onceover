#!/usr/bin/env python3
"""Drive the demo app with real input and log what happened.

Clicks land on the controls' real rectangles, read from the page itself through
the window title, so a layout change cannot silently send the task somewhere
else. Events are written with absolute epoch ms, the same shape the Windows
hooks produce.
"""
import json, os, re, subprocess, sys, time

DIR = sys.argv[1] if len(sys.argv) > 1 else "/tmp/onetake/demo"
WIN = sys.argv[2] if len(sys.argv) > 2 else ""
EV = os.path.join(DIR, "events.jsonl")
os.makedirs(DIR, exist_ok=True)
f = open(EV, "w", buffering=1)
ENV = {**os.environ, "DISPLAY": os.environ.get("DISPLAY", ":99")}


def xd(*args):
    return subprocess.run(["xdotool", *map(str, args)], capture_output=True, text=True, env=ENV)


def ev(**kw):
    kw["t"] = int(time.time() * 1000)
    f.write(json.dumps(kw) + "\n")


def rects():
    for _ in range(80):
        name = xd("getwindowname", WIN).stdout.strip()
        if name.startswith("RECTS "):
            try:
                return json.loads(name[6:])
            except json.JSONDecodeError:
                pass
        time.sleep(0.15)
    raise SystemExit("no geometry from the page; title was %r" % name)


def center(r):
    return (r[0] + r[2] // 2, r[1] + r[3] // 2)


def move(x, y, steps=18, gap=0.016):
    cur = getattr(move, "_p", (800, 450))
    for i in range(1, steps + 1):
        t = i / steps
        e = t * t * (3 - 2 * t)  # ease in and out, like a hand
        nx = int(cur[0] + (x - cur[0]) * e)
        ny = int(cur[1] + (y - cur[1]) * e)
        xd("mousemove", nx, ny)
        ev(type="move", x=nx, y=ny)
        time.sleep(gap)
    move._p = (x, y)


def click(x, y, after=0.45):
    move(x, y)
    xd("click", 1)
    ev(type="click", x=x, y=y, button=1)
    time.sleep(after)


def type_into(rect, text, sensitive=False, delay=42, after=0.25):
    x, y = center(rect)
    click(x, y, after=0.22)
    for ch in text:
        xd("type", ch)
        time.sleep(delay / 1000.0)
    ev(type="type", x=x, y=y, text=text, field=list(rect), sensitive=sensitive)
    time.sleep(after)


def idle(seconds):
    time.sleep(seconds)


def main():
    r = rects()
    idle(2.2)
    click(*center(r["newinv"]), after=1.1)
    r = rects()
    type_into(r["cust"], "Acme Studios", delay=55)
    type_into(r["email"], "billing@acme.example", sensitive=True, delay=38)
    idle(1.4)
    type_into(r["desc"], "Design retainer, December", delay=34)
    type_into(r["amt"], "1200", delay=70)
    idle(2.6)
    click(*center(r["vat"]), after=0.9)
    idle(1.2)
    click(*center(r["export"]), after=1.3)
    idle(2.6)
    f.close()


main()
