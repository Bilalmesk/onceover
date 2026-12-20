#!/usr/bin/env python3
"""How much of a clip is actually still.

A video of steps should be still while a step happens and move only when it
travels between steps. The clip this replaced was in motion in 96% of its
frames, because its camera followed the pointer continuously. This measures the
same thing on the finished file: decode the frames small and grey, compare each
one with the one before it, and count the frames that changed.

    python3 scripts/stillness.py clip.mp4            # report
    python3 scripts/stillness.py clip.mp4 --min 70   # and fail under 70% still
"""

import argparse
import subprocess
import sys

WIDTH = 320          # small enough to compare quickly, large enough to see a move
THRESHOLD = 1.5      # mean absolute difference, 0-255, that counts as a change


def frames(path):
    cmd = ["ffmpeg", "-v", "error", "-i", path, "-vf", "scale=%d:-2,format=gray" % WIDTH,
           "-f", "rawvideo", "-"]
    p = subprocess.run(cmd, capture_output=True)
    if p.returncode != 0:
        raise SystemExit("ffmpeg could not read %s: %s" % (path, p.stderr.decode()[:300]))
    data = p.stdout
    return data


def frame_size(path, width=WIDTH):
    cmd = ["ffprobe", "-v", "error", "-select_streams", "v:0",
           "-show_entries", "stream=width,height", "-of", "csv=p=0", path]
    p = subprocess.run(cmd, capture_output=True, text=True)
    if p.returncode != 0 or not p.stdout.strip():
        raise SystemExit("ffprobe could not read %s: %s" % (path, p.stderr[:300]))
    w, h = (int(v) for v in p.stdout.strip().split(",")[:2])
    out_h = max(2, round(h * width / w / 2) * 2)
    return width * out_h


def measure(path, width=WIDTH, threshold=THRESHOLD):
    data = frames(path)
    # scale=320:-2 keeps the aspect, so the height is whatever ffmpeg chose;
    # read it back rather than assuming 16:9.
    size = frame_size(path, width)
    n = int(len(data) // size)
    if n < 2:
        raise SystemExit("only %d frames in %s" % (n, path))
    still = 0
    moving = 0
    biggest = 0.0
    prev = None
    for i in range(n):
        f = data[i * size:(i + 1) * size]
        if prev is not None:
            diff = sum(abs(a - b) for a, b in zip(f, prev)) / len(f)
            if diff > threshold:
                moving += 1
                biggest = max(biggest, diff)
            else:
                still += 1
        prev = f
    compared = still + moving
    return {"frames": n, "compared": compared, "still": still, "moving": moving,
            "still_pct": 100.0 * still / compared if compared else 0.0, "biggest": biggest}


def main(argv):
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument("clip")
    ap.add_argument("--min", type=float, default=0, help="fail under this percentage of still frames")
    ap.add_argument("--threshold", type=float, default=THRESHOLD)
    a = ap.parse_args(argv)
    m = measure(a.clip, threshold=a.threshold)
    print("%s: %d frames, %d still, %d moving, %.1f%% still (threshold %.1f, biggest move %.1f)"
          % (a.clip, m["frames"], m["still"], m["moving"], m["still_pct"], a.threshold, m["biggest"]))
    if a.min and m["still_pct"] < a.min:
        print("too much motion: %.1f%% still, wanted at least %.0f%%" % (m["still_pct"], a.min))
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
