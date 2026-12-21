# Onceover

Record a task once on screen. Get a video of the steps, a written guide and a
clickable walkthrough out of that one recording, with no editing and nothing
leaving your machine.

![A step of the video: the window in a rounded card, held still on the New invoice button, captioned "1 / 7 Click New invoice"](site/assets/step-video.gif)

The GIF at the top is one of the things the app makes: the short loop it cuts from the clip, at the step whose frame is held longest.

**[Download for Windows](https://github.com/Bilalmesk/onceover/releases/latest)** - one `Onceover-Setup.exe`, no account, no key. It is not code-signed, so Windows shows its "unknown publisher" warning once.

## What it makes

- **A video of the steps.** One still shot of what you touched, captioned with its number and name, the whole window for a beat between steps, and the waiting cut out. It holds still while you work and moves only when it travels: 86% of its frames are still, and the build fails if that drops under 70%. It is about one window: if you switch to something else mid-recording, that stretch is covered and the clip says how much, and each step lands on the action it shows.
- **A guide.** One step per action, each with a screenshot cropped to the control, the control outlined, and a line of text read off the screen.
- **A Markdown copy of that guide.** The same steps as text, with the screenshots beside it in `guide/`, for the wiki or the repo where the team already writes.
- **A walkthrough.** The same steps as a clickable page, where clicking the highlighted control moves to the next step and can play that moment of the video.
- **A short loop of one step.** A GIF cut from that video at the step whose frame is held longest, 720px wide, for the top of a README or a ticket where a video will not play.
- **All of it as one file.** The walkthrough carries its screenshots and its video inside it, so it can be sent as one thing. If the video is too big to travel inside (over 20 MB), the page says so where the sender can read it, rather than arriving without the playback.

Everything runs on the machine: no account, no upload, no model, no key. The only thing it needs is `ffmpeg` beside it.

## Where it runs

- **Windows 10 and 11, 64-bit:** the whole app - recording, the window, the builds and the installer.
- **Linux:** recording works against an X display and is what the demo and the tests use; there is no Linux window, so the app is a Windows app.
- **macOS:** nothing. It does not compile there.

## Licence

MIT, in `LICENSE`. The binary also carries other people's work - the Go standard library and the Go font the step captions are drawn with - and those terms are in `NOTICE` beside it.

The name is not unique: there is an unrelated `onceover` on PyPI, a Rust data-profiling library for Polars. This is not that; this one records screens.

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

## Run it from source

```sh
go build -o bin/onceover ./cmd/onceover
bash demo/run-demo.sh /tmp/onetake/take1          # records the demo take
./bin/onceover build --dir /tmp/onetake/take1 --title "How to create an invoice in Ledgerly" --app Ledgerly
```

Needs `ffmpeg`, `Xvfb`, `xdotool` and Chrome for the demo capture. Tesseract is
optional and not needed by the app: step labels come from the control's own name
in the accessibility tree first, the optical reader second, and with neither the
step says what was done - `Click in Notepad` - rather than `Click here`.

## Known imperfections in the current output

- One label in the demo guide reads "Total" where the click was on the VAT
  toggle; that take was made before labels came from the accessibility tree, and
  the switch has no name of its own.
- When neither accessibility tree can name a control and the optical reader has
  no text either, a step describes what was done instead of naming it. Both
  trees are asked - the older one for classic Win32 controls, UI Automation for
  what WinUI, WPF and browsers report - so this is the floor, not the goal.
- A field that neither tree will name is not recorded at all: the text typed
  into it is dropped and the step says the value was withheld. That is
  deliberate. A field can be a password, and a take that guessed wrong cannot be
  un-shared.
- The source is 1600x900, so a 2.3x zoom is an upscale and looks soft. Capturing
  at 1920x1080 or higher fixes it.
- The clip is silent. No narration, no music.

## Writing rules for the interface

- **Digits stay Western in both languages**, including inside Arabic text: 7 خطوات, 15.9 ثانية, 1920x1080. The interface is full of sizes, resolutions and timestamps, and Western digits read faster in a mixed line.
- **Control names are never translated.** A step that says `Click "Save & export"` keeps the English in quotes in Arabic too, because that is the text the reader will see on their own screen. The sentence around it is translated; the quoted label is not.
- Arabic strings are written by me, not by a native speaker. They are reviewed before anything ships, from one generated page: `docs/arabic-review.md`, written by `scripts/strings.mjs` and checked in CI so it cannot drift from the app.

## What is proven, and what is not

The proof table, the run numbers and the story of what the Windows runner taught us live in **[docs/status.md](docs/status.md)**, so this page can be about the thing rather than about the building of it.

## What is next

- **A take you can run again.** A take is a script as much as a recording: it knows each step's moment, its control and its name. Replaying it against the live app turns "is this guide still true?" into a list - step 4 no longer finds "New invoice" - which is the thing a screen recorder cannot tell you today. The design is written ([`docs/replay.md`](docs/replay.md)) and the first slice exists: the resolution rules, the report, and the rule for a name that carries data like an invoice number. What is not built yet is the live-window side of it and the actions.
- **Higher-DPI capture.** The zoom is soft because the crop is taken from the capture at native pixels and blown up: a 686x492 window gives a 312x175 crop at the 2.2x limit. Windows will give the pixels if the capture asks for them, and a step that is not close enough to read the control is not doing its job, so this is a fix rather than a limitation to live with.
- **The Arabic**, reviewed by a native speaker from `docs/arabic-review.md`.
- **Typed text on Windows** from the keystrokes themselves, rather than the key-character fallback.
