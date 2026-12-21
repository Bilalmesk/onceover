# What is proven, and what is not

Every claim this project makes about itself, with the run that showed it. A row
says `proven` only where a run did; a row with no run has no evidence and says
so. The Windows job in `.github/workflows/ci.yml` builds, vets, tests, records a
real desktop, opens the window, installs the app, records and builds a take, and
uploads what it built.

## The table

| Area | State | Evidence |
| --- | --- | --- |
| Capture (Linux, Xvfb framebuffer) | **proven** | `demo/run-demo.sh` records a real 1600x900 display for 26 s |
| Event stream (clicks, moves, typing) | **proven** on Linux via the demo driver | `demo/drive.py`, `events.jsonl` |
| A video made of steps, not a moving camera | **proven** | the clip is one held shot per step with the whole window between them (`internal/stepcut` tests), and the finished file is measured: 86% of its frames are still, against 71% for the camera clip it replaced, and 96% of that one's frames moved at all. `scripts/stillness.py` is the measure and the run fails under 70% |
| The window knows which build it is | **proven** | the version is stamped from one variable, the page reads it from the engine and shows it, and the page check fails if the two disagree; a build with `-X main.version=9.9.9` prints `onceover 9.9.9`, which is the check that the stamp reaches the binary at all |
| Clip render (card, shadow, pointer, pulse) | **proven** | `out/clip.mp4`, frames checked by eye |
| Idle compression | **proven** | `internal/timeline` tests, 26 s -> 15.7 s on the demo |
| Guide (crop, outline, label, blur) | **proven** | `out/guide.html`, screenshots checked |
| Walkthrough | **proven** | `out/demo.html` |
| Blurring a field the recorder marks private | **engine only, nothing marks one** | the engine blurs a field in the clip and in the pictures when an event carries the flag, and the demo driver sets that flag by hand; nothing in the app sets it - no key, no menu, no password-box detection - so a take of a form records the form. This is the same sentence the site and the release notes carry |
| Typed text from keystrokes on Windows | **unproven, with a fallback** | the hook fires, and `ToUnicode` decoded nothing on a hosted runner (run 50533807586). The recorder now falls back to the key's own character (letters, digits, space, punctuation) when the layout cannot answer, so a step says `Type "INVOICE 4821"` instead of saying nothing; no run has shown it yet |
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
| Step labels from the control's own name, not from pixels | **proven** | the take's guide reads `Click "Text Editor"`, `Click "Edit"`, `Click "Search with Bing... Ctrl+E"` - names the application reported in its accessibility tree, with no optical reader involved |
| A field a person types into is named by its own control | **proven** | run 50683863442: `type "acme": name="Customer name" rect=176,231,340,23 field=176,231,340,23 sensitive=false`, the rectangle within 4 px of the control's own (the provider reports the client area inside the border), and the same assertion at another control goes red - `the check went red where it should` |
| A field Windows marks private is not recorded | **proven** | run 50683863442: a Win32 password box is `protected=true` to MSAA and `isPassword=true` to UI Automation; typing into it with the pointer parked on the title bar came back `type "": ... sensitive=true because="password"`, and a Chromium password field was seen by both trees once Chrome's accessibility engine was up |
| Text with no control named is withheld | **proven** | run 50683863442: a run typed at a button came back `type "": ... sensitive=true because="no-control"`, and the build prints `withheld: N typing run(s) not recorded (no-control 1, password 1)` |
| Control rectangles and captured pixels are the same space | **proven** | run 50683863442: the probe makes the process DPI aware (`dpi process=system`) and both proofs fail without that line; the recorder refuses to record if `GetProcessDpiAwareness` says the process is not aware |
| The take's left edge | **measured on every take, not moved** | run 50683863442: `crop: the take's left edge is the window's own at x=47 (the column outside it differs on 52% of rows, the edge has 353 colours, and it matches the desktop elsewhere on 0% of rows)`. The check reports three numbers and does not move the cut; moving it on a wrong reading failed the cut rule on run 50683484022 |
| A take cut to the window the task happened in | **proven** | run 50609151620: the take is the window at 686x492 inside a 1600x900 desktop, the clip is 746x552 around it, and the step pictures carry no desktop at their edges. `internal/capture` tests cover the frames, the events and the guide built from the result | `internal/capture` tests: a 1024x768 capture cut to a 700x500 window, the frames re-cut, the events moved into the new origin, and a guide built from the result (`out/guide/step-02.png` is the window, not the desktop) |
| The take is the window and nothing else | **proven** | run 50609151620, and the cut rounds inwards to even pixels so nothing behind the window can come along at its edge: a take is at most one pixel a side smaller than the window as drawn (`internal/capture`: 47,40 686x493 drawn, 48,40 684x492 cut) | the cut rounds inwards to even pixels, so nothing behind the window can come along at its edge: a take is at most one pixel a side smaller than the window as drawn, which is the trade the reveal notes make (`internal/capture`: 47,40 686x493 drawn, 48,40 684x492 cut) |
| Clicks in the app's own window are not steps | **proven** | run 50609151620: the stop click never became a step, and `internal/capture` covers the drop rule | `internal/capture` tests: a click marked `drop` never becomes a step, so stopping a recording cannot appear in it |
| The app out of the way while recording | **proven** | run 50604771393: `prove: the app's window is minimised: true`, and the take carries no frame with the app over the task |
| Stopping with a key instead of a click | **proven** | run 50604771393: `tray: recording notice shown, Ctrl+Alt+S stops it`, and the take ended there rather than on a click |
| A notice in the notification area while recording | **proven** | run 50604771393: `tray: recording notice shown, Ctrl+Alt+S stops it`, so a recording is never stoppable only by memory |
| The app's own icon on the window and in the notification area | **unproven** | drawn from one PNG at 32 and 16 pixels through `CreateIconFromResourceEx`; no run has shown it yet |
| The mark on the shortcuts the installer writes | **proven** | every run: the install step asserts that `onceover.ico` exists beside the app and that the desktop shortcut's `IconLocation` points at it, and the job fails when either stops being true |
| The guide and the walkthrough opening inside the window | **proven in a browser, not yet in WebView2** | `ui/app.html` frames them and plays the clip in its own player; the page check runs in Chrome on every push |

The Windows job in `.github/workflows/ci.yml` builds, vets, tests, records a real
1024x768 desktop, opens the window, installs the app, records and builds a take,
and uploads what it built. A row above says `proven` only where a run showed it.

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

## What a recording looks like now

Recording is one click and then nothing to look at, on purpose:

1. Click **Record**. The window minimises before the first frame is taken, so it
   is not on top of the thing being taught and it is not in the picture.
2. Do the task in the application you are teaching.
3. Press **Ctrl+Alt+S**. The take ends, the window comes back, and the build
   starts by itself.

The capture is of the whole desktop, because the window a person works in is not
known until they start working in it. When the take ends it is: the window that
was clicked in most is found, the frames are cut to it, and every event moves
into its origin. A click that is not in that window - on this app, on the
taskbar, on anything else - is not part of the task and does not become a step.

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

## A clip is about one window, and only its opening is enforced

A clip may only ever contain the take's own window. The opening is now enforced:
the clip starts at the first frame where that window is frontmost, taken from the
take's focus events, and the cut is printed with the window's name and the
milliseconds removed (`clip: the window is "Untitled - Notepad" from 3.0s; 0 ms
before it was cut`). This was not always true. A Windows run on 20 December
produced a clip whose first 50 of 107 frames were the runner's own PowerShell
console, because the clip started from arithmetic rather than from what was in
front.

**A clip's picture is the frame the timeline asked for** (v0.1.10). It was not:
the card's image was cached and reused while the camera was still, so the picture
froze at the last frame before the camera moved and the clip opened on the window
that had been gone for two seconds. The cache is gone, and the frame the renderer
holds is now the one containing the moment it asked for rather than one before
it. Found by the frame-0 check on two runs in a row, and proved on the same take:
frame 0 reads 255 against the take's 231, where it read 32 before.

**The middle is enforced by covering, not by cutting** (v0.1.9). The take's
focus events give the stretches where its window was not in front, and those
frames are covered with a flat surface while the step's caption stays on it. The
build prints how many frames and how long: `masked: 36 frames (1.5s) where
another window was in front`. Masking was chosen over cutting because every
measurement in the product is in source milliseconds - cutting would invalidate
the clock the steps, captions and zoom are placed on - and because a clip that
jumps reads as a mistake rather than as an edit.

Two things this does not cover, both known: the **guide's pictures** are not
masked, so a step whose screenshot falls inside a covered stretch still shows
what was on screen at that moment; and a **title that changes without a focus
change** is only matched when the leading asterisk is the difference, so a window
that renames itself some other way is treated as another window and covered.

## The video's clock and the events' clock are not the same clock

The events are stamped when they happen; the video's first frame is whenever the
encoder started writing. On the Windows take the video was about 0.8 s behind,
measured by finding the frame where the picture changes from the console to the
window (between 1.0 and 1.5 s of video) and comparing it with the focus event
that says the window came to the front (2002 ms). Every shot was landing on the
moment after the click rather than on the click.

The offset is measured per take, not tuned: the build looks for the largest
change in the seconds around the moment the window came to the front, takes its
midpoint as the video's own time for that moment, and moves every step back by
the difference. A change under 25 out of 255 is not treated as a window switch,
so motion inside a window does not become a fake offset, and a measurement
outside -0.5 s to 2.5 s is discarded rather than applied.

## The measurement of the clock, and what it can and cannot say yet

The proof now measures whether the correction landed: `scripts/clipcheck.py
--source` reads the take's own video, where the camera never moves, takes the
box of the control the step used, finds the frame where the picture there
changes, and compares it with the line the build printed for that step. The
allowance is two frames.

State as of 21 December, on the Windows proof take from run 50697186952:

- three steps, three different change frames (2833, 3416 and 3541 ms), so the
  boxes are measuring their own control and not a shared whole-frame signal;
- step 1 landed 15 ms from its action with a 29 ms offset applied, which is the
  first number from this pipeline worth believing;
- steps 2 and 3 landed 89 ms and 590 ms away, and the reason is the take, not
  the measurement: the clip's first two seconds were the previous window (the
  runner's own console), so those boxes measured scrolling console text. The
  frame-0 and card-mean checks caught that separately.

Two things the check cannot yet say, both recorded rather than dropped:

- **A step can land mid-zoom.** When the measurement moved from the clip to the
  source, the clip-side onset check went away with it, and that was the only
  thing that would have noticed a step whose moment falls while the camera is
  moving. Nothing checks for it today.
- **The trim's floor compared two clocks, and now does not.** The clip's start
  was clamped with `front`, an event time from the take's events, against a trim
  expressed in source milliseconds. v0.1.8 converts it into the picture's clock
  with the measured offset before comparing, and `TestTheTrimFloorIsInThePicturesClock`
  pins that: an action at 3000 ms with a 200 ms offset and a window front at
  2600 ms puts the floor at 2400 ms of video. That is what the unit test proves -
  the comparison, not that a capture can no longer open on the previous window.
  The take that showed it has not been reproduced, and the fix has not been seen
  to prevent it in the field.
