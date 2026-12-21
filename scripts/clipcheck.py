#!/usr/bin/env python3
"""Check the take's clip against what the build said it drew.

This is the block that decided nothing for five runs: it lived in PowerShell, it
threw on the shape of a value before it compared anything, and every red run
died inside it rather than on the product. It is here instead, where it can be
run, and it reads ffprobe as JSON rather than splitting a line - the shape of an
answer is the library's problem now, not a cast's.

What it checks, in the order a person would:
  1. the build's own log says where the window was, where the take was cut, and
     where the card sits in the clip;
  2. the take is the cut rectangle, and the cut is the drawn rectangle rounded
     even - the one-pixel difference, explained rather than wondered about;
  3. the clip is the card plus its margin, and the card is where the log said;
  4. the clip's card looks like the take's own step picture;
  5. nothing is drawn outside the card, sampled in the first, middle and last
     frame rather than judged from a contact sheet, and measured as what is
     outside the card rather than as the frame's average.
  6. where the build put each step's moment, against where the take's own video
     changes at that step's control - the source, not the clip, because the
     clip's first change at a step is the zoom to the shot.

Known hole, recorded rather than dropped: the clip-side check that used to
measure step onsets went away when this moved to the source, and with it the
only thing that would notice a step whose moment falls while the camera is
moving. A step can be exactly on its action and still land mid-zoom; that is a
design problem, not a timing one, and nothing checks for it today.
"""

import argparse
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile

MARGIN = 30  # the build's pad: render.CardGeometry's default

# How late a click's consequence may arrive before it is reported as late
# rather than as a step in the wrong place, and where "the app took its time"
# stops explaining it. Measured on two Windows takes: the Find dialog opened
# 600 and 626 ms after its click, a menu 14 and 15 ms.
LATE_MS = 250
TOO_LATE_MS = 1000

# The three lines the build prints. scripts/../internal/logline owns the format
# and a Go test checks these same patterns against it, so a change on either
# side fails a test rather than a run.
PATTERNS = {
    "drawn": r"crop: the window is at (-?\d+),(-?\d+) (\d+)x(\d+) as drawn",
    "cut": r"the take is (-?\d+),(-?\d+) (\d+)x(\d+) \(the window as drawn is",
    "card": r"clip: source (\d+)x(\d+) -> card (\d+)x(\d+) at (\d+),(\d+) in (\d+)x(\d+)",
}


def parse_log(text):
    """The last occurrence of each line, as tuples of ints. Missing ones are None."""
    out = {}
    for name, pat in PATTERNS.items():
        found = None
        for m in re.finditer(pat, text or ""):
            found = tuple(int(g) for g in m.groups())
        out[name] = found
    return out


def rects_ok(take, drawn, cut, card):
    """The arithmetic the log's numbers have to satisfy. Returns [(name, ok, detail)]."""
    checks = []
    if cut is None:
        return [("the take's cut rectangle", False, "the build never printed it")], None
    if take is not None:
        ok = (take.get("width"), take.get("height")) == (cut[2], cut[3])
        checks.append(("take.json is the cut rectangle", ok,
                       "take.json says %sx%s, the cut is %dx%d" % (take.get("width"), take.get("height"), cut[2], cut[3])))
    if drawn is not None:
        # The cut has to be inside the window as drawn. Rounding to even can only
        # move inwards: a pixel of desktop down the edge of a picture is a
        # promise broken, and the pictures are shown at a size where two pixels
        # read as a window that does not sit flush.
        inside = (cut[0] >= drawn[0] and cut[1] >= drawn[1] and
                  cut[0] + cut[2] <= drawn[0] + drawn[2] and
                  cut[1] + cut[3] <= drawn[1] + drawn[3])
        checks.append(("the take is inside the window as drawn", inside,
                       "cut %d,%d %dx%d, drawn %d,%d %dx%d" % (cut + drawn)))
        lost_w = (cut[0] - drawn[0]) + (drawn[0] + drawn[2] - cut[0] - cut[2])
        lost_h = (cut[1] - drawn[1]) + (drawn[1] + drawn[3] - cut[1] - cut[3])
        checks.append(("the cut loses at most two pixels a side", lost_w <= 4 and lost_h <= 4,
                       "%d across, %d down" % (lost_w, lost_h)))
    for i, name in enumerate(("x", "y", "width", "height")):
        checks.append(("the cut's %s is even" % name, cut[i] % 2 == 0, "cut %d" % cut[i]))
    return checks, (card[2], card[3], card[4], card[5]) if card else None


def probe(clip):
    """The clip's own size and frame count, from ffprobe's JSON."""
    cmd = ["ffprobe", "-v", "error", "-select_streams", "v:0", "-count_frames",
           "-show_entries", "stream=width,height,nb_read_frames:format=duration",
           "-of", "json", clip]
    r = subprocess.run(cmd, capture_output=True, text=True)
    if r.returncode != 0:
        return None, "ffprobe exited %d: %s" % (r.returncode, (r.stderr or r.stdout).strip()[:400])
    try:
        doc = json.loads(r.stdout)
    except json.JSONDecodeError as e:
        return None, "ffprobe's answer is not JSON (%s): %s" % (e, r.stdout[:400])
    streams = doc.get("streams") or []
    if not streams:
        return None, "ffprobe found no video stream: %s" % r.stdout[:400]
    s = streams[0]
    frames = s.get("nb_read_frames")
    try:
        frames = int(frames)
    except (TypeError, ValueError):
        frames = 0
    try:
        duration = float((doc.get("format") or {}).get("duration") or 0)
    except (TypeError, ValueError):
        duration = 0.0
    return {"width": s.get("width"), "height": s.get("height"),
            "frames": frames, "seconds": duration}, ""


def yavg(args):
    """Mean luma of one frame through a filter chain, or None."""
    r = subprocess.run(["ffmpeg", "-v", "error", "-i", args[0], "-vf", args[1],
                        "-frames:v", "1", "-f", "null", "-"],
                       capture_output=True, text=True)
    m = re.findall(r"YAVG=([0-9.]+)", (r.stdout or "") + (r.stderr or ""))
    return float(m[-1]) if m else None


def mean_luma(path, vf):
    """Mean luma over everything the filter chain emits, exactly.

    Every frame is scaled to a single grey pixel and the pixels are averaged
    here, so the answer is the mean of what was asked for and nothing else.
    The version this replaced read the *last* YAVG out of ffmpeg's log, which
    is frame 1 when the graph emits two frames and the whole clip when it emits
    a hundred: the same check meant two different things on two machines, and
    the label said neither.
    """
    r = subprocess.run(["ffmpeg", "-v", "error", "-i", path, "-vf", vf,
                        "-f", "rawvideo", "-"], capture_output=True)
    out = r.stdout or b""
    if not out:
        return None
    return sum(out) / len(out)


def card_mean(clip, card, frame=None):
    """Mean luma of the card: over the whole clip, or over one frame.

    "The card" means every frame unless a frame is named - that is what the
    name says, and a clip that goes wrong halfway is only caught by the whole
    thing.
    """
    cw, ch, cx, cy = card
    vf = "crop=%d:%d:%d:%d,scale=1:1,format=gray" % (cw, ch, cx, cy)
    if frame is not None:
        vf = "select=eq(n\\,%d),%s" % (frame, vf)
    return mean_luma(clip, vf)


def source_box(click, size, rect=None, pad=24):
    """The box the source measurement looks at, clamped to the frame.

    The action's own consequence appears at the control that was used, so the
    take's own control rectangle is the box when it has one - a fixed box is
    wide enough to include the next control along, which is how a step came
    back with the frame its neighbour changed on. With no rectangle, a small
    box around the point that was clicked.
    """
    fw, fh = size
    if rect and len(rect) == 4 and rect[2] > 0 and rect[3] > 0:
        x, y, w, h = int(rect[0]) - pad, int(rect[1]) - pad, int(rect[2]) + 2 * pad, int(rect[3]) + 2 * pad
    else:
        w, h = 160, 120
        x, y = int(click[0]) - w // 2, int(click[1]) - h // 2
    w, h = min(w, fw), min(h, fh)
    x = max(0, min(x, max(0, fw - w)))
    y = max(0, min(y, max(0, fh - h)))
    return (w, h, x, y)


def boxes_overlap(a, b):
    """Whether two (w, h, x, y) boxes share any pixels."""
    aw, ah, ax, ay = a
    bw, bh, bx, by = b
    return ax < bx + bw and bx < ax + aw and ay < by + bh and by < ay + ah


def frame_changed(clip, card, threshold=40, lag=1):
    """How many pixels changed by more than a threshold, frame to frame.

    With lag 2 the count is between a frame and the frame two later, so a change
    that is undone by then - a caret blink, an encoder blip - does not count and
    a change that stays does. Both are needed: the floor tells a glyph from a
    caret, and the lag tells a glyph from a blink.

    A mean over the whole box cannot see text: a line of glyphs is a few hundred
    pixels inside a quarter of a million, so it averages to 0.14 out of 255 while
    a blinking caret averages to 0.55 - the caret looks like the bigger event and
    the typing disappears. Counting pixels that actually changed does not care
    how small the changed area is, only whether anything changed.
    """
    cw, ch, cx, cy = card
    vf = "crop=%d:%d:%d:%d,format=gray" % (cw, ch, cx, cy)
    r = subprocess.run(["ffmpeg", "-v", "error", "-i", clip, "-vf", vf,
                        "-f", "rawvideo", "-"], capture_output=True)
    buf = r.stdout or b""
    n = cw * ch
    frames = [buf[i * n:(i + 1) * n] for i in range(len(buf) // n)]
    out = []
    for i in range(len(frames) - lag):
        a, b = frames[i], frames[i + lag]
        out.append(sum(1 for p, q in zip(a, b) if abs(p - q) > threshold))
    return out


def frame_diffs(clip, card, size=32):
    """How much the card's picture changes from one frame to the next.

    The clock correction is open-loop: the build measures how far the video is
    ahead of the picture, applies it, and nothing checks the result. This is the
    closed loop - it reads the picture instead of the build's own claim. Each
    frame is reduced to a 32x32 grey thumbnail of the card and compared with
    the frame before it, so the answer is about what a person would see change
    rather than about encoder noise.
    """
    cw, ch, cx, cy = card
    vf = "crop=%d:%d:%d:%d,scale=%d:%d,format=gray" % (cw, ch, cx, cy, size, size)
    r = subprocess.run(["ffmpeg", "-v", "error", "-i", clip, "-vf", vf,
                        "-f", "rawvideo", "-"], capture_output=True)
    buf = r.stdout or b""
    n = size * size
    frames = [buf[i * n:(i + 1) * n] for i in range(len(buf) // n)]
    return [sum(abs(a - b) for a, b in zip(frames[i], frames[i + 1])) / float(n)
            for i in range(len(frames) - 1)]


def own_stretch(steps, i, margin_ms=60):
    """The stretch of time this step owns, so its search cannot reach a neighbour.

    Two steps 600 ms apart with a 600 ms window each can both see the same
    change, and one of them will report the other's action as its own. The
    window is bounded by the midpoints to the neighbouring steps' moments.
    """
    st = steps[i]
    # None, not a sentinel: a sentinel of -1 read as a bound and collapsed the
    # window for the last step to nothing, so the last step of every take was
    # reported as "no change big enough" and never measured at all.
    lo, hi = None, None
    if i > 0 and steps[i - 1].get("t") is not None:
        lo = (steps[i - 1]["t"] + st["t"]) / 2.0 + margin_ms
    if i + 1 < len(steps) and steps[i + 1].get("t") is not None:
        hi = (st["t"] + steps[i + 1]["t"]) / 2.0 - margin_ms
    return lo, hi


TYPE_FLOOR = 50
TYPE_LAG = 2


def onset_typing(adjacent, lasting, ms, fps, span_ms=900, lo_ms=None, hi_ms=None,
                 floor=TYPE_FLOOR, lag=TYPE_LAG):
    """Where typing starts showing in the picture, in source ms.

    `adjacent` counts changed pixels between frame i and i+1; `lasting` counts
    them between frame i and frame i+lag+1. Both are inside the field's own
    rectangle.

    The onset is the first frame whose change is still there `lag` frames later
    and is above `floor`. The two conditions do different jobs. The lag rejects
    anything that is undone - a caret that appears at frame i is gone at i+1, so
    nothing between i and i+lag differs, and a single encoder blip behaves the
    same way. The floor rejects what a caret can reach at all: on two real
    Windows takes a caret changes 36 pixels and the first glyph of "invoice
    4821" changes 92.

    The rule this replaced wanted three consecutive frames above 80. It cannot
    fire on a real field: at 24 fps the count drops to 0 between keystrokes, so
    a real typing run reads 92 0 77 73 61 0 57 0 64 36 0 76 86 68 12 72 and
    never has three frames in a row above anything. The 218/400/443/528 it was
    tuned on came from a still fixture whose whole line changes at once.

    The answer is the frame where the change first shows, not the frame the
    proof starts from: lasting[i] says the change is somewhere in (i, i+lag],
    and adjacent says which of those frames it is.
    """
    half = int(span_ms * fps / 1000.0)
    mid = int(ms * fps / 1000.0)
    lo, hi = max(0, mid - half), min(len(lasting), len(adjacent) - 1, mid + half)
    if lo_ms is not None:
        lo = max(lo, int(lo_ms * fps / 1000.0))
    if hi_ms is not None:
        hi = min(hi, int(hi_ms * fps / 1000.0))
    if hi <= lo:
        return None
    # The change has to arrive at frame i+1 and still be there `lag` frames
    # later. Arriving is adjacent[i+1] above the floor: the frame before it
    # differs from it by a glyph's worth. Staying is lasting[i], the frame
    # before the arrival against the frame lag further on: a blip that is gone
    # by then reads 0 there, and a glyph reads its own size.
    #
    # Both halves are needed and the arrival must clear the floor too. With a
    # bare "> 0" for the arrival, a 36-pixel caret appearing one frame before
    # the first keystroke was reported as the onset, because the keystroke
    # itself satisfied the staying test from the frame before it.
    for i in range(lo, hi):
        if lasting[i] < floor or adjacent[i + 1] < floor:
            continue
        at = (i + 1) * 1000.0 / fps
        return at, at - ms
    return None


def owner(steps, at):
    """Which step's moment a change at `at` is nearest, and so belongs to.

    Stretches partition time, but changes belong to actions: a repaint after a
    typing run finishes lands in the next step's stretch, and measuring it there
    reports a step in the wrong place when the step is where it should be.
    """
    best, bestd = None, None
    for st in steps:
        t = st.get("t")
        if t is None:
            continue
        d = abs(at - t)
        if bestd is None or d < bestd:
            best, bestd = st.get("n", 0), d
    return best


def offset_verdict(results, build_off, stamped, limit):
    """Which offset the picture shows, and whether it is the one the build used.

    A step's gap is where the picture changes minus where the build placed the
    step, so gap = the action's own latency + (the build's offset - the true
    one). Every step being out by the same amount is not several misplaced
    steps, it is one wrong number, and this says so before any step is judged.

    Typing is the only action with a physical bound on its latency: a glyph is
    in the next frame or two, 0 to 42 ms at 24 fps. So a take that stamps where
    typing began measures the offset rather than guessing it. A take whose type
    event is the last keystroke cannot - that gap is the length of the run - and
    says so.

    Without typing, a click's consequence cannot arrive before the click, which
    bounds the error from one side; clicks that also agree with each other bound
    it from the other.

    Returns (ok, detail, err), where err is how far the build's offset is from the
    one the picture shows - zero when only clicks could bound it, because a
    click's own latency is not separable from the offset.
    """
    if not results:
        return False, "no step could be measured, so nothing checks the offset", 0.0
    typing = [r for r in results if r["kind"] == "type" and stamped is not False]
    clicks0 = [r for r in results if r["kind"] == "click"]
    # Typing measures the offset only when the video showed the typing. A glyph
    # is in the frame after its keystroke, so a first change hundreds of
    # milliseconds later is a repaint of a picture that did not update - and
    # run 50795408359 has one, flat from 2.08s to 3.0s across eleven typed
    # characters. There the typing is the outlier and the clicks are the
    # evidence, so the line says which rather than blaming the offset.
    if typing and clicks0:
        tg = typing[0]["gap"]
        cg = sorted(c["gap"] for c in clicks0)
        if abs(tg) > 250 and abs(cg[0]) <= limit:
            return True, (
                "the clicks land %+.0f ms from their steps, but typing's first change is %+.0f ms after its "
                "keystroke, which is longer than a glyph's latency: this video did not show the typing, and "
                "the offset is not the suspect" % (cg[0], tg)), 0.0
    if typing:
        r = typing[0]
        gap = r["gap"]
        return abs(gap) <= limit, (
            "step %d is typing and a glyph appears within a frame of its keystroke: the build used %d ms, "
            "the first glyph is at %+.0f ms from where it placed the step, so the true offset is %.0f ms "
            "(limit %.0f)" % (r["n"], build_off, gap, build_off - gap, limit)), gap
    if stamped is False and any(r["kind"] == "type" for r in results):
        why = " (this take's type event is its last keystroke, so its gap is the length of the run, not the offset)"
    else:
        why = ""
    # A type step on a take that does not stamp its start says nothing about the
    # offset: its gap is how long the person took to type. Bounding the offset
    # from a consequence that cannot arrive before its action means the clicks.
    clicks = [r for r in results if r["kind"] == "click"]
    if not clicks:
        return True, ("no click in this take bounds the offset, and there is no typing that says where its run "
                      "began, so this run cannot check it" + why), 0.0
    gaps = sorted(r["gap"] for r in clicks)
    low, spread = gaps[0], gaps[-1] - gaps[0]
    if low < -limit:
        return False, (
            "every step is at least %.0f ms early and a click's consequence cannot arrive before the click, "
            "so the build's offset of %d ms is at least %.0f ms too big%s"
            % (-low, build_off, -low, why)), 0.0
    if low > limit and spread <= 2 * limit:
        return False, (
            "every step is at least %.0f ms late and they agree within %.0f ms, so the build's offset of "
            "%d ms is %.0f ms too small%s" % (low, spread, build_off, low, why)), 0.0
    return True, (
        "the fastest click lands %.0f ms after its step and the steps spread over %.0f ms, which is the "
        "app's own paint rather than one wrong number%s" % (low, spread, why)), 0.0


def onset(diffs, ms, fps, span_ms=900, quiet=6, lo_ms=None, hi_ms=None, floor_min=0.1, floor_frac=0.05):
    """Where the step's action starts showing in the picture, in clip ms.

    The frame whose change rises furthest above the frames just before it,
    nearest the step's moment. The version before this one wanted the frames
    before it to be flatly still, and that made the answer depend on how long
    the clip's head was: a build with a longer head had something in the quiet
    window, the real onset was skipped, and the check reported a change 800 ms
    away from the one it meant. A rise is measured against its own neighbours,
    so it does not care what the head looks like.

    Returns (clip_ms, off_ms) or None when nothing changed.
    """
    half = int(span_ms * fps / 1000.0)
    mid = int(ms * fps / 1000.0)
    lo, hi = max(0, mid - half), min(len(diffs), mid + half)
    if lo_ms is not None:
        lo = max(lo, int(lo_ms * fps / 1000.0))
    if hi_ms is not None:
        hi = min(hi, int(hi_ms * fps / 1000.0))
    if hi <= lo:
        return None
    # A threshold in absolute terms would be a number for one camera and one
    # font size: typing a line of text into a field moves a thumbnail a
    # hundredth as much as a window opening does. The floor comes from the
    # window's own noise instead, so the answer is "this frame rose above what
    # this picture does when nothing happens".
    window = diffs[lo:hi] or [0.0]
    # The floor is a fraction of the biggest change the window has in it, not an
    # absolute number: an absolute floor either lets noise through (0.14 passed
    # as an action) or hides a real change, and which one it does depends on the
    # size of the box and the contrast of the picture. A change has to be a real
    # fraction of what this window is capable of.
    floor = max(floor_min, floor_frac * max(window))
    # The earliest frame that rises above the floor, not the biggest: an
    # action's onset is the first thing it changes, and the largest single
    # change is as likely to be the fourth character of a word as its first.
    best = None
    for i in range(lo, hi):
        before = diffs[max(0, i - quiet):i]
        if not before:
            continue
        if diffs[i] - max(before) >= floor:
            best = i
            break
    if best is None:
        return None
    at = best * 1000.0 / fps
    return at, at - ms


def outside_mean(clip, card, frame, size):
    """Mean luma of everything outside the card, in one frame.

    Painted-black-and-averaged is the same measurement done badly: the card is
    most of the frame, so a capture drawn edge to edge only lifts the answer to
    about 47 against a backdrop of 18 - a threshold nobody should have to trust.
    Subtracting the card's own area from the frame's mean gives what is actually
    outside it: about 16 for the backdrop, about 200 for a capture drawn beyond
    the card. The gap is the point.
    """
    cw, ch, cx, cy = card
    width, height = size
    total, area = width * height, cw * ch
    if total <= area:
        return None
    fm = yavg([clip, "select='eq(n\\,%d)',signalstats,metadata=print:file=-" % frame])
    cm = yavg([clip, "select='eq(n\\,%d)',crop=%d:%d:%d:%d,signalstats,metadata=print:file=-" % (
        frame, cw, ch, cx, cy)])
    if fm is None or cm is None:
        return None
    return (fm * total - cm * area) / (total - area)


# The logs and takes the parsing has to survive. Each is a shape a real one has
# taken: two takes in one log, a take with no crop, a rectangle one pixel odd.
SELFTEST_CASES = [
    ("a take cut from a window",
     'crop: the window is at 47,40 686x493 as drawn (GetWindowRect says 40,40 700x500)\n'
     'crop: the task happened in "Notepad"; the take is 48,40 684x492 (the window as drawn is 47,40 686x493)\n'
     'clip: source 684x492 -> card 684x492 at 30,30 in 744x552\n',
     {"drawn": (47, 40, 686, 493), "cut": (48, 40, 684, 492), "card": (684, 492, 684, 492, 30, 30, 744, 552)}),
    ("two takes in one log: the last one is the take",
     'crop: the window is at 10,10 400x300 as drawn (GetWindowRect says 10,10 400x300)\n'
     'crop: the task happened in "A"; the take is 10,10 400x300 (the window as drawn is 10,10 400x300)\n'
     'clip: source 400x300 -> card 400x300 at 30,30 in 460x360\n'
     'crop: the window is at 47,40 686x493 as drawn (GetWindowRect says 40,40 700x500)\n'
     'crop: the task happened in "B"; the take is 48,40 684x492 (the window as drawn is 47,40 686x493)\n'
     'clip: source 684x492 -> card 684x492 at 30,30 in 744x552\n',
     {"drawn": (47, 40, 686, 493), "cut": (48, 40, 684, 492), "card": (684, 492, 684, 492, 30, 30, 744, 552)}),
    ("a take that was never cut",
     'crop: no window was used during this take, so it stays the whole screen\n'
     'clip: source 1024x768 -> card 1024x768 at 30,30 in 1084x828\n',
     {"drawn": None, "cut": None, "card": (1024, 768, 1024, 768, 30, 30, 1084, 828)}),
    ("nothing at all",
     '',
     {"drawn": None, "cut": None, "card": None}),
]


def stamps_typing_start(take_path):
    """Does this take say where its typing began, or only where it ended?

    A type event written by the current build carries "start" and "end": T is
    the first keystroke and End is the last. A take recorded before that fix
    carries neither, and its T is the last keystroke, so the picture has
    already changed by the moment the step claims. That difference is the only
    thing that decides whether a type step that cannot be measured is a known
    limit of an old take or a defect in this one.

    True when the take's events carry either field, False when it has type
    events and none of them does, None when the events cannot be read - which
    is not a licence to assume either answer.
    """
    if not take_path:
        return None
    ev = os.path.join(os.path.dirname(os.path.abspath(take_path)), "events.jsonl")
    if not os.path.exists(ev):
        return None
    saw_type = False
    try:
        with open(ev, encoding="utf-8", errors="replace") as f:
            for line in f:
                line = line.strip()
                if not line:
                    continue
                try:
                    e = json.loads(line)
                except ValueError:
                    continue
                if e.get("type") != "type":
                    continue
                saw_type = True
                if e.get("start") or e.get("end"):
                    return True
    except OSError:
        return None
    return False if saw_type else None


def selftest():
    bad = 0
    # The card mean has to mean what its name says. A clip with a known-dark
    # opening and a bright remainder must read bright over the whole clip and
    # dark on frame 0; the version this replaced read frame 1 on CI and the
    # whole clip locally, so it passed both ways and described neither.
    if shutil.which("ffmpeg"):
        d = tempfile.mkdtemp(prefix="clipcheck-")
        try:
            clip = os.path.join(d, "two.mp4")
            subprocess.run(["ffmpeg", "-y", "-v", "error", "-f", "lavfi",
                            "-i", "color=c=black:s=160x90:r=10:d=1",
                            "-f", "lavfi", "-i", "color=c=white:s=160x90:r=10:d=2",
                            "-filter_complex", "[0:v][1:v]concat=n=2:v=1:a=0",
                            "-pix_fmt", "yuv420p", clip], check=True)
            whole = card_mean(clip, (160, 90, 0, 0))
            first = card_mean(clip, (160, 90, 0, 0), frame=0)
            # Between the two, not either one: a whole-clip mean of a one-second
            # black and two-second white clip is 170, and a function that
            # returned a single frame would give 0 or 255.
            ok = (whole is not None and first is not None
                  and 120 < whole < 220 and first < 20)
            bad += 0 if ok else 1
            print("%s %-46s %s" % ("ok  " if ok else "WRONG",
                                   "the card mean is the whole clip, not a frame",
                                   "whole %.1f, frame 0 %.1f" % (whole or -1, first if first is not None else -1)))
        finally:
            shutil.rmtree(d, ignore_errors=True)
    else:
        print("skip the card mean is the whole clip, not a frame   no ffmpeg")
    for name, text, want in SELFTEST_CASES:
        got = parse_log(text)
        ok = got == want
        bad += 0 if ok else 1
        print("%s %-46s %s" % ("ok  " if ok else "WRONG", name, got))
    # The arithmetic, on the rectangle the last real run drew: 47,40 686x493.
    # The cut is the same window rounded inwards to even pixels.
    checks, card = rects_ok({"width": 684, "height": 492}, (47, 40, 686, 493), (48, 40, 684, 492),
                            (684, 492, 684, 492, 30, 30, 744, 552))
    ok = all(c[1] for c in checks) and card == (684, 492, 30, 30)
    bad += 0 if ok else 1
    print("%s %-46s %d checks, card %s" % ("ok  " if ok else "WRONG", "a cut rounded inwards passes", len(checks), card))
    # And the shape that broke it: the old cut rounded the origin down, which
    # put a column of the desktop down the left edge of every picture.
    checks, _ = rects_ok({"width": 686, "height": 492}, (47, 40, 686, 493), (46, 40, 686, 492), None)
    ok = not all(c[1] for c in checks)
    bad += 0 if ok else 1
    print("%s %-46s %s" % ("ok  " if ok else "WRONG", "a cut outside the window fails",
                           [c[0] for c in checks if not c[1]]))
    # And a take that disagrees with the cut.
    checks, _ = rects_ok({"width": 682, "height": 492}, (47, 40, 686, 493), (48, 40, 684, 492), None)
    ok = not all(c[1] for c in checks)
    bad += 0 if ok else 1
    print("%s %-46s %s" % ("ok  " if ok else "WRONG", "a take that disagrees with the cut fails",
                           [c[0] for c in checks if not c[1]]))
    # The closed loop itself, on synthetic frames: a still clip that changes at
    # 1600 ms. A step whose moment is 1604 is the same moment; one whose moment
    # is 2260 is a third of a second away and has to be caught. Without the
    # second case this check would pass on a measurement that never moved.
    fps = 30.0
    diffs = [0.2] * 120
    for i in range(48, 52):
        diffs[i] = 6.0
    near = onset(diffs, 1604, fps)
    far = onset(diffs, 2260, fps)
    ok = (near is not None and abs(near[1]) <= 2 * 1000.0 / fps
          and far is not None and abs(far[1]) > 2 * 1000.0 / fps)
    bad += 0 if ok else 1
    print("%s %-46s %s" % ("ok  " if ok else "WRONG", "a change at the step's moment passes, a late one fails",
                           "near %s, far %s" % (None if near is None else round(near[1]),
                                                None if far is None else round(far[1]))))
    # And a clip where nothing ever changes cannot prove anything, so it is not
    # allowed to look like a pass.
    still = onset([0.1] * 120, 1000, fps)
    bad += 0 if still is None else 1
    print("%s %-46s %s" % ("ok  " if still is None else "WRONG", "a still clip measures nothing", still))

    # And the boxes have to be boxes. A crop that is ignored, or a difference
    # taken over the whole frame and then reported against a box, gives every
    # step the same answer - which is how two steps 600 ms apart came back with
    # the same change frame on a real take. Two halves of a picture that change
    # a second apart have to be measured a second apart.
    if shutil.which("ffmpeg"):
        d = tempfile.mkdtemp(prefix="clipcheck-box-")
        try:
            clip = os.path.join(d, "halves.mp4")
            subprocess.run(["ffmpeg", "-y", "-v", "error",
                            "-f", "lavfi", "-i", "color=c=black:s=640x360:r=24:d=3",
                            "-vf", "drawbox=enable='gte(t,1)':x=0:y=0:w=300:h=360:color=white:t=fill,"
                                   "drawbox=enable='gte(t,2)':x=340:y=0:w=300:h=360:color=white:t=fill",
                            "-pix_fmt", "yuv420p", clip], check=True)
            left = onset(frame_diffs(clip, (300, 300, 10, 30)), 1000, 24.0)
            right = onset(frame_diffs(clip, (300, 300, 340, 30)), 2000, 24.0)
            ok = (left is not None and right is not None
                  and abs(left[0] - 1000) <= 2 * 1000.0 / 24
                  and abs(right[0] - 2000) <= 2 * 1000.0 / 24)
            bad += 0 if ok else 1
            print("%s %-46s %s" % ("ok  " if ok else "WRONG", "each box sees only its own half",
                                   "left %s, right %s" % (None if left is None else round(left[0]),
                                                          None if right is None else round(right[0]))))
        finally:
            shutil.rmtree(d, ignore_errors=True)
    else:
        print("skip each box sees only its own half                 no ffmpeg")

    # The take says which build recorded it, and the verdict for a type step
    # that cannot be measured turns on it. A classifier that always answered
    # the same way would excuse a defect on a fixed build or fail a known limit
    # on an old take, and both read as a green check.
    d = tempfile.mkdtemp(prefix="clipcheck-stamp-")
    try:
        cases = [
            ("a take whose type events carry the start", [{"t": 1000, "type": "type", "end": 1400}], True),
            ("a take recorded before the stamp fix", [{"t": 1400, "type": "type"}], False),
            ("a take with no type event at all", [{"t": 1000, "type": "click"}], None),
            ("a take whose events cannot be read", None, None),
        ]
        got = []
        for label, events, want in cases:
            sub = tempfile.mkdtemp(dir=d)
            take = os.path.join(sub, "take.json")
            with open(take, "w", encoding="utf-8") as f:
                f.write("{}")
            if events is not None:
                with open(os.path.join(sub, "events.jsonl"), "w", encoding="utf-8") as f:
                    for e in events:
                        f.write(json.dumps(e) + "\n")
            got.append((label, stamps_typing_start(take), want))
        ok = all(g == w for _, g, w in got)
        bad += 0 if ok else 1
        print("%s %-46s %s" % ("ok  " if ok else "WRONG", "the take says which build recorded it",
                               ", ".join("%s %s" % (g, "want %s" % w if g != w else "") for _, g, w in got)))
    finally:
        shutil.rmtree(d, ignore_errors=True)

    # The typing onset, on the three cases the rule has to tell apart: a caret
    # blinking on its own, a one-character value, and a two-character one. The
    # rule before this wanted three consecutive frames above 80 and could not
    # fire on a real field at all; these fixtures say the replacement fires on
    # the first glyph even when the value is one character, and does not fire on
    # the caret.
    if shutil.which("ffmpeg"):
        d = tempfile.mkdtemp(prefix="clipcheck-typing-")
        try:
            def typed(name, extra=""):
                path = os.path.join(d, name + ".mp4")
                vf = ("drawbox=x=40:y=40:w=2:h=16:color=white:t=fill:enable='lt(mod(n\\,16)\\,8)'"
                      + ("," + extra if extra else ""))
                subprocess.run(["ffmpeg", "-y", "-v", "error", "-f", "lavfi",
                                "-i", "color=c=0x404040:s=320x120:r=24:d=2", "-vf", vf,
                                "-pix_fmt", "yuv420p", path], check=True)
                adj = frame_changed(path, (320, 120, 0, 0))
                lag = frame_changed(path, (320, 120, 0, 0), lag=TYPE_LAG + 1)
                return onset_typing(adj, lag, 1250, 24.0, span_ms=1200), max(adj[:28] or [0])

            caret, caret_max = typed("caret")
            one, _ = typed("one", "drawbox=x=60:y=40:w=10:h=16:color=white:t=fill:enable='gte(n\\,30)'")
            two, _ = typed("two", "drawbox=x=60:y=40:w=10:h=16:color=white:t=fill:enable='gte(n\\,30)',"
                                  "drawbox=x=74:y=40:w=10:h=16:color=white:t=fill:enable='gte(n\\,36)'")
            # A single-frame blip: a big change that is gone by the next frame.
            # Nothing a person did looks like that, and treating it as the start
            # of typing would put the step where the encoder hiccuped.
            blip, _ = typed("blip", "drawbox=x=200:y=40:w=60:h=60:color=white:t=fill:enable='eq(n\\,10)'")
            # The caret arriving a couple of frames before the first keystroke,
            # which is what a real take does: the onset is the glyph, not the
            # caret that blinked on just before it.
            caret_then_glyph, _ = typed("caret-then-glyph",
                                        "drawbox=x=40:y=40:w=2:h=16:color=white:t=fill:enable='eq(n\\,29)',"
                                        "drawbox=x=60:y=40:w=10:h=16:color=white:t=fill:enable='gte(n\\,30)'")
            near = lambda got: got is not None and abs(got[0] - 1250) <= 2 * 1000.0 / 24
            # The caret clip and the plain one have their glyph at the same
            # frame, so the two must give the same answer. Anything else means
            # the caret moved the onset.
            ok = (caret is None and blip is None and near(one) and near(two)
                  and caret_then_glyph is not None and one is not None
                  and round(caret_then_glyph[0]) == round(one[0]))
            bad += 0 if ok else 1
            print("%s %-46s %s" % ("ok  " if ok else "WRONG", "typing starts on the first glyph, not the caret",
                                   "caret %s (changes %d px), a one-frame blip %s, one character %s, two %s, "
                                   "a caret one frame before the glyph %s"
                                   % (None if caret is None else round(caret[0]), caret_max,
                                      None if blip is None else round(blip[0]),
                                      None if one is None else round(one[0]),
                                      None if two is None else round(two[0]),
                                      None if caret_then_glyph is None else round(caret_then_glyph[0]))))
        finally:
            shutil.rmtree(d, ignore_errors=True)
    else:
        print("skip typing starts on the first glyph, not the caret     no ffmpeg")

    print("%d wrong" % bad)
    return 0 if bad == 0 else 1


def main(argv):
    p = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    p.add_argument("--log", help="the build's log (prove.log)")
    p.add_argument("--take", help="the take directory, for take.json")
    p.add_argument("--clip", help="the clip to check")
    p.add_argument("--shot", help="the take's own step picture, for the brightness comparison")
    p.add_argument("--steps", help="the built steps.json, for whether each action lands where the build put it")
    p.add_argument("--source", help="the take's own video, where the camera never moves")
    p.add_argument("--skip-surround", action="store_true")
    p.add_argument("--selftest", action="store_true")
    a = p.parse_args(argv)
    if a.selftest:
        return selftest()

    failures = []

    def say(name, ok, detail):
        print("%s %-52s %s" % ("ok  " if ok else "FAIL", name, detail), flush=True)
        if not ok:
            failures.append(name)

    # A note is a printed fact that does not decide the verdict. It exists for
    # one case: a step that cannot be measured on a take whose own events say
    # why. A note is never a silent pass - the aggregate line below counts it
    # and names it, and the same skip on a take that does not say why is a FAIL.
    def note(name, detail):
        print("%s %-52s %s" % ("note", name, detail), flush=True)

    log = ""
    if a.log:
        with open(a.log, encoding="utf-8", errors="replace") as f:
            log = f.read()
    take = None
    if a.take:
        with open(a.take, encoding="utf-8", errors="replace") as f:
            take = json.load(f)
    parsed = parse_log(log)
    for name in ("drawn", "cut", "card"):
        say("the log printed the %s rectangle" % name, parsed[name] is not None,
            str(parsed[name]) if parsed[name] else "not found in %s" % a.log)

    checks, card = rects_ok(take, parsed["drawn"], parsed["cut"], parsed["card"])
    for name, ok, detail in checks:
        say(name, ok, detail)

    if parsed["card"] is None or card is None:
        # A log without the crop line is a build that never said where the
        # window was, and a check that cannot read the geometry has nothing to
        # measure. It failed above; this stops here rather than crashing on the
        # None that says so.
        print("\n%d check(s) failed" % len(failures), flush=True)
        return 1
    vw, vh = parsed["card"][0], parsed["card"][1]

    info, err = probe(a.clip)
    if info is None:
        say("the clip can be read", False, err)
        print("\n%d check(s) failed" % len(failures), flush=True)
        return 1
    say("the clip can be read", True, "%sx%s, %d frames, %.1fs" % (
        info["width"], info["height"], info["frames"], info["seconds"]))
    say("the clip's size is the card plus its margin",
        (info["width"], info["height"]) == (card[0] + 2 * MARGIN, card[1] + 2 * MARGIN),
        "clip %sx%s, card %dx%d with a %dpx margin" % (info["width"], info["height"], card[0], card[1], MARGIN))
    say("the card is where the log said",
        (card[2], card[3]) == ((info["width"] - card[0]) // 2, MARGIN),
        "card %dx%d at %d,%d in %sx%s" % (card[0], card[1], card[2], card[3], info["width"], info["height"]))
    say("the card is the take's own shape",
        vh and abs(card[0] / card[1] - vw / vh) < 0.01,
        "card %dx%d for a %dx%d take" % (card[0], card[1], vw, vh))

    if a.shot:
        shot = yavg([a.shot, "signalstats,metadata=print:file=-"])
        cm = card_mean(a.clip, (card[0], card[1], card[2], card[3]))
        say("the clip's card looks like the take's step picture",
            shot is not None and cm is not None and abs(cm - shot) <= 35,
            "card %.3f against the picture's %.3f" % (cm or -1, shot or -1))
        # The opening is the frame that matters: a whole-clip average hides two
        # seconds of the wrong window inside a minute of the right one, which is
        # exactly how a clip that began on the runner's console passed this
        # check. Frame 0 has to be the take too.
        first = card_mean(a.clip, (card[0], card[1], card[2], card[3]), frame=0)
        say("the clip's first frame is the take's window",
            shot is not None and first is not None and abs(first - shot) <= 35,
            "frame 0 card %.3f against the picture's %.3f" % (first if first is not None else -1, shot or -1))

    # The closed loop. The build measures how far the events run ahead of the
    # events, adds that to every step's moment and prints where each step then
    # sits in the source. This reads the source instead of the build's claim:
    # where does the picture around the click actually change, against where
    # the build put the step. Two frames is the allowance.
    #
    # The source, not the clip, because the clip's camera moves: the first
    # thing that changes in a finished clip is the zoom to the shot, which the
    # design places before the step on purpose. Measuring that measures the
    # camera and says nothing about the clock.
    if a.source:
        if not a.steps:
            say("the source can be checked", False, "--source needs --steps to know the steps")
        else:
            with open(a.steps, encoding="utf-8", errors="replace") as f:
                steps = json.load(f)
            placed = {}
            build_off = 0
            for m in re.finditer(r"clock: step (\d+) sits at source (-?\d+) ms \(event -?\d+, offset (-?\d+) ms\)", log):
                placed[int(m.group(1))] = int(m.group(2))
                build_off = int(m.group(3))
            for m in re.finditer(r"clock: step (\d+) sits at source (-?\d+) ms", log):
                placed.setdefault(int(m.group(1)), int(m.group(2)))
            sinfo, serr = probe(a.source)
            if sinfo is None:
                say("the source can be read", False, serr)
            else:
                sfps = (sinfo["frames"] / sinfo["seconds"]) if sinfo["seconds"] else 0.0
                say("the source can be read", bool(sfps),
                    "%sx%s, %d frames, %.1fs" % (sinfo["width"], sinfo["height"], sinfo["frames"], sinfo["seconds"]))
                # Three frames, not two: menu clicks measured 14, 15, 88 and 90
                # ms after the click across four Windows takes, so an app's own
                # paint variance straddles a two-frame allowance and a 90 ms
                # paint is not a step in the wrong place. Three frames is 125 ms
                # at 24 fps and still catches a step that is half a second out.
                limit = 3 * 1000.0 / (sfps or 25)
                results = []
                skipped = []
                # Asked once, of the take's own events, and printed every run:
                # whether a type step's moment is where the run began.
                stamped = stamps_typing_start(a.take)
                if stamped is True:
                    note("the take says where its typing began",
                         "its type events carry start and end, so a type step's moment is the first keystroke")
                elif stamped is False:
                    note("the take says where its typing began",
                         "it does not: it was recorded before the type stamp fix, so a type step's "
                         "moment is the last keystroke and cannot be measured")
                else:
                    note("the take says where its typing began",
                         "it cannot be read: no events.jsonl beside %s" % (a.take or "no --take"))

                # Every step is measured first and judged afterwards, because
                # the offset is judged before the steps are: one wrong offset
                # moves every step, and a run that says so once is worth more
                # than a run that says it three times in three ways.
                for si, st in enumerate(steps):
                    n = st.get("n", 0)
                    if n not in placed:
                        say("step %d was placed by the build" % n, False, "the build printed no line for it")
                        continue
                    click = st.get("click") or [0, 0]
                    # A click's consequence is usually not inside the control
                    # that was clicked: a menu item 34x19 opens its menu below
                    # itself, a button opens a dialog elsewhere. So a click is
                    # measured over the whole window, and what keeps it honest
                    # is the step's own stretch rather than a small box. Typing
                    # lands where the field is, so a type step keeps its box.
                    if st.get("kind") == "click":
                        box = (sinfo["width"], sinfo["height"], 0, 0)
                    else:
                        # No padding for a type step: the control's rectangle is
                        # the field, and padding pulls in the window's edge and
                        # scrollbar, which change before the first keystroke -
                        # with 8 px of padding the onset moved 200 ms earlier
                        # and with 24 px it vanished.
                        box = source_box(click, (sinfo["width"], sinfo["height"]), st.get("control"), pad=0)
                    adjacent = frame_changed(a.source, box)
                    lo_ms, hi_ms = own_stretch(steps, si)
                    # A click's consequence cannot arrive before the click, so a
                    # click is searched from an allowance before its moment, not
                    # from the midpoint to the step before it. That midpoint let
                    # a step see the tail of the step before: on run 50799771286
                    # step 2's stretch reached back to 2950 and it took the
                    # repaint at 3042 - 172 ms after step 1's typing run ended -
                    # and reported -658 while its own menu was opening at 3583.
                    # This is a narrower search, on the one side where a
                    # consequence is impossible.
                    if st.get("kind") == "click":
                        floor_ms = st.get("t", 0) - limit
                        if lo_ms is None or floor_ms > lo_ms:
                            lo_ms = floor_ms
                    # A click is looked for as far ahead as a late consequence
                    # is still explicable; the lateness itself is judged below,
                    # not by whether the search could reach it.
                    span = 600
                    if st.get("kind") == "click":
                        span = TOO_LATE_MS + 200
                    # Every change has an owner: the step whose moment it is
                    # nearest. A change nearer another step's moment is not
                    # available to this one, so a step is never measured against
                    # its neighbour's action - and when the only change in reach
                    # belongs to another step, this step is unmeasured and says
                    # so rather than reporting a number that is about something
                    # else.
                    got = None
                    for _ in range(6):
                        if st.get("kind") == "click":
                            # A click's consequence is a discrete thing appearing -
                            # a menu, a dialog - so the frame that shows it is a
                            # large fraction of what the window can do. Typing
                            # ramps and needs the earliest crossing instead. With
                            # the ramp's fraction, run 50804508509 measured step
                            # 2 on a 0.4 repaint of the field 550 ms after the
                            # typing ended, when the menu itself was a 2.6
                            # change 22 ms before the click.
                            got = onset(adjacent, st.get("t", 0), sfps, span_ms=span, lo_ms=lo_ms,
                                        hi_ms=hi_ms, floor_min=80, floor_frac=0.4)
                        else:
                            lasting = frame_changed(a.source, box, lag=TYPE_LAG + 1)
                            got = onset_typing(adjacent, lasting, st.get("t", 0), sfps, span_ms=span,
                                               lo_ms=lo_ms, hi_ms=hi_ms)
                        if got is None or owner(steps, got[0]) == n:
                            break
                        # This change belongs to another step: look past it.
                        lo_ms = got[0] + 1000.0 / (sfps or 25)
                        got = None
                    if got is None:
                        # A step that could not be measured is not a pass, and
                        # the two lines that judge it say the same thing. The
                        # only skip this check excuses is a type step on a take
                        # whose events carry no start stamp: there the moment
                        # really is the last keystroke, the picture really has
                        # changed before it, and no measurement of that step is
                        # possible. That is a note, and the aggregate line
                        # counts it and names it. Every other skip - including
                        # a type step on a take that does stamp its start -
                        # fails here and in the aggregate.
                        reason = "no change big enough in its own stretch"
                        excused = False
                        if st.get("kind") == "type":
                            if stamped is True:
                                reason = ("a type step on a take that stamps the start of its run "
                                          "could not be measured: the fix is in this take, so this is a "
                                          "defect rather than a known limit")
                            elif stamped is False:
                                reason = ("this take was recorded before the type stamp fix, so the "
                                          "step's moment is the last keystroke and the picture changes "
                                          "before it")
                                excused = True
                            else:
                                reason = ("a type step could not be measured and this take's events "
                                          "cannot say whether its moment is the start or the end of the run")
                        skipped.append((n, reason, excused))
                        if excused:
                            note("step %d is not measured" % n, reason)
                        else:
                            say("step %d could not be measured" % n, False, reason)
                        continue
                    at, off = got
                    results.append({"n": n, "kind": st.get("kind"), "box": box, "at": at,
                                    "gap": at - placed[n]})

                # The one number every step depends on, before the steps it
                # moves. Nothing verified it until now: each rewrite made the
                # number move and called that proof, and a step reading close to
                # zero proves nothing when the error hides inside the allowance.
                ok, detail, off_err = offset_verdict(results, build_off, stamped, limit)
                say("the offset is the one the picture shows", ok, detail)

                measured = 0
                seen = []
                late = []
                for r in results:
                    measured += 1
                    seen.append((r["n"], r["box"], r["at"]))
                    # The offset line above owns a wrong offset, and this line
                    # owns where the step sits. Judging the step on the build's
                    # placement while the offset is a frame out charges the step
                    # for the offset's error twice: run 50800757892 failed step 2
                    # at -148 ms when the offset it was placed by was 35 ms from
                    # the one the picture shows and the click itself was 23 ms
                    # from its own change.
                    gap = r["gap"] - off_err
                    # A click whose consequence is a cold dialog arrives after
                    # the click, by design: the product takes a click's picture
                    # before the click, so the step is not misplaced when the
                    # dialog opens later. It is reported as late with its number
                    # and counted separately, and it only fails past a second,
                    # where "the app took its time" stops explaining it.
                    # Measured on two Windows takes: 600 and 626 ms for the
                    # Find dialog, 14 and 15 ms for a menu that opens at once.
                    if r["kind"] == "click" and gap > LATE_MS:
                        late.append((r["n"], round(gap)))
                        say("step %d's consequence arrives late" % r["n"], gap <= TOO_LATE_MS,
                            "the build put it at source %.0f ms, the picture changes %.0f ms later, "
                            "%.0f ms once the offset's %+.0f ms is taken out "
                            "(late beyond %.0f ms is expected for a dialog; beyond %.0f ms is not)"
                            % (placed[r["n"]], r["gap"], gap, off_err, LATE_MS, TOO_LATE_MS))
                        continue
                    say("step %d's moment sits on the action" % r["n"],
                        abs(gap) <= limit,
                        "the build put it at source %.0f ms, the picture changes at %.0f ms, off %+.0f ms "
                        "(limit %.0f; %+.0f ms once the offset's %+.0f ms is taken out)"
                        % (placed[r["n"]], r["at"], r["gap"], limit, gap, off_err))
                # Every step measured, or a printed reason for each one that was
                # not. This line owns the verdict, and it agrees with the
                # per-step lines: a skip that was a FAIL there is an unexplained
                # skip here, and a skip that was a note there is counted as
                # excused here. Nothing is ever silently a pass.
                excused = [n for n, why, ex in skipped if ex]
                unknown = [(n, why) for n, why, ex in skipped if not ex]
                # A run that passes with two late-consequence steps has to read
                # differently from one that passes with none, and the lateness
                # stays visible as a number rather than becoming a tolerance
                # nobody can see.
                say("every step was measured, or its reason is on this run",
                    measured + len(skipped) == len(steps) and not unknown,
                    "%d of %d measured, %d late-consequence%s, %d skipped on a take recorded before "
                    "the type stamp fix%s, %d unexplained%s"
                    % (measured, len(steps), len(late),
                       "" if not late else " (" + ", ".join("step %d +%d ms" % (n, ms) for n, ms in late) + ")",
                       len(excused),
                       "" if not excused else " (" + ", ".join("step %d" % n for n in excused) + ")",
                       len(unknown),
                       "" if not unknown else ": " + ", ".join("step %d" % n for n, _ in unknown)))
                # Two boxes that do not overlap cannot see the same local change.
                # If they report the same frame, the crop is not being applied
                # or the difference is being taken over the whole frame, and
                # every number in this block is then a number about the whole
                # picture wearing a box's name.
                clash = None
                for i in range(len(seen)):
                    for j in range(i + 1, len(seen)):
                        (bn, bb, bms), (cn, cb, cms) = seen[i], seen[j]
                        if boxes_overlap(bb, cb):
                            continue
                        if abs(bms - cms) <= 1000.0 / (sfps or 25):
                            clash = (bn, cn, bms)
                say("no two disjoint boxes see the same change", clash is None,
                    "boxes are local" if clash is None else
                    "steps %d and %d both see the change at %.0f ms, so the box is not being applied" % clash)

    if not a.skip_surround:
        frames = sorted({0, info["frames"] // 2, max(info["frames"] - 1, 0)})
        for n in frames:
            v = outside_mean(a.clip, (card[0], card[1], card[2], card[3]), n,
                             (info["width"], info["height"]))
            say("frame %d of %d draws nothing outside the card" % (n, info["frames"]),
                v is not None and v <= 45, "outside the card %.2f (limit 45)" % (v if v is not None else -1))

    print("\n%d check(s) failed" % len(failures) if failures else "\nall checks passed", flush=True)
    return 1 if failures else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
