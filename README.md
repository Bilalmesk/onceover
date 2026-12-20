# Onceover

Record a task once on screen. Get three things out of it, with no editing:

- a **clip** worth watching: the screen in a rounded card, the camera pushing in on
  the action, a clean pointer, clicks that pulse, and the waiting cut out;
- a **guide**: one step per action, each with a screenshot cropped to the control,
  the control outlined, and a line of text read off the screen;
- a **walkthrough**: the same steps as a clickable page, where clicking the
  highlighted control moves to the next step and can play that moment of the clip.

Everything runs on the machine. No account, no upload, no model, no key.

## Status, honestly split

| Area | State | Evidence |
| --- | --- | --- |
| Capture (Linux, Xvfb framebuffer) | **proven** | `demo/run-demo.sh` records a real 1600x900 display for 26 s |
| Event stream (clicks, moves, typing) | **proven** on Linux via the demo driver | `demo/drive.py`, `events.jsonl` |
| Camera path (zoom, glide, clamp) | **proven** | `internal/camera` tests + frames inspected |
| Clip render (card, shadow, pointer, pulse) | **proven** | `out/clip.mp4`, frames checked by eye |
| Idle compression | **proven** | `internal/timeline` tests, 26 s -> 15.7 s on the demo |
| Guide (crop, outline, OCR label, blur) | **proven** | `out/guide.html`, screenshots checked |
| Walkthrough | **proven** | `out/demo.html` |
| Redaction of typed fields | **proven** | step 3 of the demo guide is blurred |
| Typed text from keystrokes on Windows | **unproven** | the hook fires; `ToUnicode` decoded no character on a hosted runner (run 50533807586) |
| Typed text read back off the field | **proven on Linux** | with the keystroke text stripped from the events, the guide still says `Type "Acme Studios"` |
| Capture on Windows (GDI BitBlt) | **proven** | run 50533807586: a real 1024x768 desktop captured at 10 fps |
| Mouse and keyboard hooks on Windows | **proven** | run 50533807586: a click landed within 12 px of where it was sent, and the keyboard callback fired |
| The app window (Win32 frame + WebView2) | **proven** | run 50563181308: the page loads in WebView2 with its own script running (`href`, `readyState`, body length and the Record button are read out of the page itself) |
| The installer | **proven** | run 50544712732: install, launch from the installed copy, uninstall, with the shortcuts checked |
| A build on Windows (clip, guide, walkthrough) | **proven** | run 50559870550: `finishing the clip` then `done`, clip 40662 bytes with the guide and the walkthrough beside it |
| The page's script running inside the WebView2 window | **proven** | run 50602404923: the page's own scripts run, the button has a handler, and a real mouse click on it starts a recording. The cause of the long failure was the app turning JavaScript off through a miscounted settings slot; every setting is now read back and printed |
| A take recorded from the installed app's Record button | **proven** | run 50602404923: a real click on the glass started it, and the take came out with clip 673848 bytes, guide 558126 bytes (three steps) and walkthrough 560269 bytes |
| WebView2's DevTools console as a diagnostic | **unproven** | `GetDevToolsProtocolEventReceiver` for `Log.entryAdded` fails with `0x802a000c`, so the console capture subscribes to nothing. Kept because it costs nothing; it is not evidence |
| The page, in a real browser, on every push | **proven** | `scripts/pagecheck.mjs` in the linux job: the page loads, runs and reports where its Record button is |

The Windows job in `.github/workflows/ci.yml` builds, vets, tests, records a real
1024x768 desktop, opens the window, installs the app, records and builds a take,
and uploads what it built. A row above says `proven` only where a run showed it.

## How it works

```
capture ──► source.mp4 + events.jsonl        (internal/capture)
              │
              ├─► timeline: drop the idle time          (internal/timeline)
              ├─► camera:   where to look, per frame    (internal/camera)
              ├─► render:   composite -> ffmpeg -> mp4  (internal/render)
              ├─► guide:    steps, shots, OCR, HTML     (internal/guide)
              └─► demo:     clickable walkthrough       (internal/demo)
```

A take is a directory: `take.json`, `source.mp4`, `events.jsonl`, `out/`.

## Run it

```sh
go build -o bin/onceover ./cmd/onceover
bash demo/run-demo.sh /tmp/onetake/take1          # records the demo take
./bin/onceover build --dir /tmp/onetake/take1 --title "How to create an invoice in Ledgerly" --app Ledgerly
```

Needs `ffmpeg`, `tesseract`, `Xvfb`, `xdotool` and Chrome for the demo capture.
The OCR pass is optional (`--no-ocr`): without it the guide says "Click here"
instead of the control's own label.

## Known imperfections in the current output

- One label in the demo guide reads "Total" where the click was on the VAT
  toggle; the switch has no text of its own and the nearest text won the vote.
- Labels are read from pixels, so an all-caps label can come back lower case.
- The source is 1600x900, so a 2.3x zoom is an upscale and looks soft. Capturing
  at 1920x1080 or higher fixes it.
- The clip is silent. No narration, no music.

## Writing rules for the interface

- **Digits stay Western in both languages**, including inside Arabic text: 7 خطوات, 15.9 ثانية, 1920x1080. The interface is full of sizes, resolutions and timestamps, and Western digits read faster in a mixed line.
- **Control names are never translated.** A step that says `Click "Save & export"` keeps the English in quotes in Arabic too, because that is the text the reader will see on their own screen. The sentence around it is translated; the quoted label is not.
- Arabic strings are written by me, not by a native speaker. They are reviewed before anything ships.

## What the Windows runner told us

Run 50532532980 at `72f8295` failed the self-test on one line:

    capture: 1024x768 10fps 2000ms
    hooks: 2 events: click(420,320) focus(0,0)
    FAIL: no typed text recorded - the keyboard hook is not delivering

What that log proves and what it does not: the capture path works on a hosted
runner at its real 1024x768, the mouse hook delivers a click with its
coordinates, and the message loop pumps. The keyboard side produced nothing at
all, which is ambiguous - a hook that never fired and a hook that fired but
could not decode the key look identical from outside.

So the recorder now counts callbacks: `Counts()` reports how many keyboard and
mouse callbacks fired, separately from whether a key could be turned into text.
A key that cannot be decoded is still emitted as `key` with `vk:<code>` instead
of being dropped. Injection in the self-test uses `SendInput`, with
`keybd_event` as a fallback, because a hosted runner is exactly where the
legacy call and the modern one behave differently.

The self-test now asserts that the keyboard hook fired at least once, and
reports text decoding separately: a session with no keyboard layout can deliver
keys and decode none of them, and that is a limitation to state, not a pass to
fake. **Typed text from keystrokes has not been proven on Windows yet.** The hook is
proven to fire; decoding a character needs a keyboard layout the session may
not have. The product answer is that typed text should not depend on the
keyboard at all: the guide reads the field's value back off the screen, which
is what the reader sees anyway, and that path is proven on Linux with the
keystroke text removed from the events entirely.

Two things learned the hard way on a Windows runner, both recorded here so the
next reader does not repeat them:

- The page's script is served **inline** in the document. Served as a separate
  request it answered 200 with `text/javascript` and the right length, and the
  WebView2 renderer never executed it, while inline script in the same page ran
  and its globals were readable through the app's own probe. The script stays a
  file of its own in the repository; the engine puts it into the page when it
  serves it.
- WebView2's DevTools protocol is **not** a working diagnostic here yet:
  `GetDevToolsProtocolEventReceiver` for `Log.entryAdded` fails with `0x802a000c`,
  so the console capture subscribes to nothing and an empty console proves
  nothing. It is kept because it costs nothing and may be fixed later; it is not
  evidence.

## A build says where it is

A build that neither finishes nor fails is worse than one that fails: the person
watching cannot tell whether to wait. The engine reports the stage and, for the
clip, the frame count - `rendering the clip 240 of 382` - on `/api/status`, and
the window can show it. A build that runs past ten minutes is stopped and
reported as `build did not finish within 10 minutes, last stage: ...` rather
than left hanging.

The CI step polls the same status and prints every line, and on failure it
prints the engine's own log before failing, so the next run says where the build
stopped instead of reporting a missing file.
