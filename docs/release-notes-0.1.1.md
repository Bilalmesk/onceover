# Onceover 0.1.1

The clip is now a video of your steps, and the window can tell you which build
you have.

## What changed

- **The clip is made of steps.** One still shot of the thing you touched, held
  for the whole of the action, captioned with its number and name, and the whole
  window for a beat between steps. It moves when it travels and holds still
  while you work: 86% of its frames are still, where the old camera clip moved
  in 96% of them.
- **The window shows its version**, under the sidebar, read from the program
  itself rather than written into the page.

## What it does not do yet

The full list is `docs/at-the-reveal.md`. The ones a person meets first:

- The guide, the walkthrough and the video are English, even when the window is
  in Arabic.
- Nothing is blurred: there is no way yet to mark a field as private.
- The stop key is fixed at Ctrl+Alt+S and cannot be changed.
- One screen, one take at a time, and a crash during a take loses it.
- The video is silent, and the executable itself has no icon.

## Install

Download `Onceover-Setup.exe` and run it. It installs for the current user, adds
a Start menu shortcut and a desktop shortcut, and leaves an entry in Apps &
features. Uninstall from there, or with `uninstall.exe --uninstall --silent`.
