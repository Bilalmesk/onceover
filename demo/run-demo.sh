#!/usr/bin/env bash
# Record the demo take: a real Xvfb display (cursor hidden, so the clip draws
# its own), a real app in Chrome at exactly 1600x900, real input from xdotool,
# and the framebuffer captured by onceover.
set -uo pipefail
ROOT=$(cd "$(dirname "$0")/.." && pwd)
TAKE=${1:-/tmp/onetake/take1}
FB=${FB:-/tmp/onetake/fb}
FPS=${FPS:-24}
SECS=${SECS:-26}
W=${W:-1600}
H=${H:-900}

pkill -f "Xvfb :99" 2>/dev/null
pkill -f "onetake/prof" 2>/dev/null
sleep 0.4
rm -rf "$TAKE" "$FB" /tmp/onetake/prof
mkdir -p "$TAKE" "$FB" /tmp/onetake

Xvfb :99 -screen 0 ${W}x${H}x24 -nolisten tcp -nocursor -fbdir "$FB" >/tmp/onetake/xvfb.log 2>&1 &
XVFB=$!
sleep 1.8
export DISPLAY=:99

google-chrome --no-sandbox --test-type --disable-gpu --disable-dev-shm-usage \
  --hide-scrollbars --force-device-scale-factor=1 \
  --user-data-dir=/tmp/onetake/prof --no-first-run --no-default-browser-check \
  --window-position=0,0 --window-size=${W},${H} \
  --app="file://$ROOT/demo/app.html" >/tmp/onetake/chrome.log 2>&1 &
CHROME=$!
sleep 6

WIN=$(xdotool search --sync --onlyvisible --class chrome 2>/dev/null | head -1)
if [ -z "${WIN:-}" ]; then echo "no chrome window"; kill $CHROME $XVFB; exit 1; fi
xdotool windowmove "$WIN" 0 0
xdotool windowsize "$WIN" ${W} ${H}
xdotool windowfocus "$WIN"
sleep 1

# Wait for the page to report its geometry.
for i in $(seq 1 60); do
  case "$(xdotool getwindowname "$WIN")" in RECTS*) break;; esac
  sleep 0.2
done
echo "window $WIN: $(xdotool getwindowname "$WIN" | cut -c1-90)"

"$ROOT/bin/onceover" record --dir "$TAKE" --fbdir "$FB" --fps "$FPS" --seconds "$SECS" --name demo &
REC=$!
for i in $(seq 1 100); do [ -f "$TAKE/take.json" ] && break; sleep 0.1; done
sleep 0.4
python3 "$ROOT/demo/drive.py" "$TAKE" "$WIN"
wait $REC
RC=$?
kill $CHROME $XVFB 2>/dev/null
wait 2>/dev/null
echo "record exit: $RC"
ls -la "$TAKE"
