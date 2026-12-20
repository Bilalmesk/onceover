# What Onceover does not do yet

The list the reveal needs: what a person will notice is missing, said out loud
before he finds it. Kept in the repository so it moves with the code, and short
enough to read out.

Last updated: the commit that makes the clip the window's own size and opens it
on the whole window.

## Language

- **The Arabic in the window is mine, unreviewed.** Every string is written by
  the agent that built the app. They are collected on one page
  (`docs/arabic-review.md`) so a native speaker can read them in one sitting;
  that reading has not happened.
- **The guide, the walkthrough and the clip are English.** The window is
  bilingual; what it produces is not. A take recorded in Arabic produces an
  English guide with Arabic screenshots in it.
- **The notification area speaks English in both languages.** Its tooltip, its
  notice and its menu are Windows strings the app does not translate yet: the
  app does not know its language until its page has loaded.

## The recording

- **The stop key is Ctrl+Alt+S and is not configurable.** It reaches the
  application being recorded as well, so an app that binds that chord still gets
  it and the recording also stops. A chord nobody would ever use was the
  alternative and it is worse.
- **One screen.** Capture is the whole desktop through BitBlt: the take is cut
  to the window the task happened in, which is right for one task on one screen.
  A task that moves between two windows, or between two monitors, is cut to the
  one it was clicked in most.
- **A crash loses the take.** Frames are written raw and encoded when the
  recording stops; if the app is killed mid-take there is a `frames.raw` and no
  `source.mp4`, and nothing offers to recover it.
- **The clip is silent.** No narration, no music.

## Privacy

- **Nothing is blurred yet.** The engine can blur a field in the clip and in the
  step pictures, and it is driven by a flag on the typing event that nothing
  sets: there is no key, no menu item and no detection of a password box. So a
  take of a form records the form, and the honest sentence at the reveal is that
  it does not redact anything yet.

## The guide

- **A control with no name gets a description, not a name.** Names come from the
  accessibility tree, then the optical reader; when neither has one the step
  says `Click in Notepad` rather than `Click here`. UI Automation, which names
  more controls than the older tree, is not wired up yet.
- **Typed text comes from the keyboard, with a fallback.** When the layout cannot
  say what a key typed - a hosted runner decodes nothing - the recorder uses the
  key's own character: letters, digits, space and common punctuation. A layout
  that is not the default one is only as good as that fallback, so an Arabic or
  French keyboard's accented characters are not guaranteed in a step title yet.

## The clip

- **The clip is the window's own size.** A 686x492 window makes a 746x552 clip:
  the capture at its own pixels with a 30px margin. Nothing is upscaled to fill
  a bigger frame, so a small window makes a small clip, and a window larger than
  1080p is scaled down to fit one.
- **The camera moves by itself.** It opens on the whole window, pushes in on the
  clicks and pulls back between them, and it glides rather than cuts. Anyone who
  wants a still of a moment has the step pictures in the guide.

## The app around it

- **The installer is not code-signed.** Windows will show its "unknown
  publisher" warning on the first run, and the person has to click through it.
- **The executable has no icon resource.** The window, the taskbar button, the
  notification area, the Start menu and desktop shortcuts all show the app's own
  mark, but `onceover.exe` itself does not: opening the folder and looking at the
  file shows the generic Windows icon. A resource needs a resource compiler at
  build time; the shortcuts carry the mark from a file the installer writes.
- **Takes cannot be deleted or renamed in the window.** They are directories on
  disk; the window lists them and opens their outputs.
- **The guide and the walkthrough open inside the window, in a frame.** They are
  pages of the app rather than files handed to a browser, but a frame is still a
  frame: a long guide scrolls with the page's own scrollbar rather than an app's.
- **One take at a time.** No queue, and no building while recording.

## Diagnostics

- **WebView2's DevTools console is not captured.** `Log.entryAdded` fails with
  `0x802a000c`, so the console probe subscribes to nothing. It costs nothing and
  is not evidence of anything.

## The zoom has a bound, not an answer

A step's crop is drawn into a card the size of the window, so every zoom is an
enlargement and the picture softens by exactly that factor. The build prints the
factor per step (`clip: step 3 crop 298x213 in a 684x492 card, scale 2.30`) and
caps it at 1.5: a crop that would be blown up further is widened instead. That
trades framing for sharpness, deliberately.

The real fix is capturing at a higher resolution than the window, so the zoom has
pixels to spend and neither is traded. That belongs with the capture backend
work, and until it lands the 1.5 is a bound rather than the answer.
