# Onceover 0.1.0

Record a task once on screen and get three things out of that one take: a short
clip, a written step-by-step guide with pictures, and a walkthrough you can
click through.

Windows 10 and 11, 64-bit. Everything happens on your machine: no account, no
upload, no model, nothing sent anywhere. The installer is not code-signed, so
Windows shows its "unknown publisher" warning the first time you run it.

## What it does

- Records the window you actually work in, cut to that window, started from the
  window or stopped with Ctrl+Alt+S.
- Builds the clip, the guide and the walkthrough from that one recording.
- Names each step from the control that was clicked, and reads typed text off
  the keyboard so the guide tells the reader what to type.
- Takes the window and nothing else. The recording is cut to the window's own
  rectangle, a pixel inside it, so nothing behind the window can show at the
  edge: a take can be one pixel a side smaller than the window as drawn, and
  that is the trade - a pixel nobody sees against a desktop nobody should.
- Speaks English and Arabic, with the window laid out right to left in Arabic.

## What it does not do yet

The full list lives in `docs/at-the-reveal.md`. The ones a person meets first:

- The guide, the walkthrough and the clip are English, even when the window is
  in Arabic.
- Nothing is blurred: there is no way yet to mark a field as private.
- The stop key is fixed at Ctrl+Alt+S and cannot be changed.
- One screen, one take at a time, and a crash during a take loses it.
- The clip is silent, and the executable itself has no icon.

## Install

Download `Onceover-Setup.exe` and run it. It installs for the current user, adds
a Start menu shortcut and a desktop shortcut, and leaves an entry in Apps &
features. Uninstall from there, or with `uninstall.exe --uninstall --silent`.
