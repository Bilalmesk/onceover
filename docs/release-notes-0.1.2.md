# Onceover 0.1.2

Two fixes to what ends up in a clip, both found by a Windows run of the app
against its own window.

## A clip never opens on a window that is not the take's

The clip starts at the first frame where the take's own window is frontmost,
taken from the take's focus events. A Windows run had been producing a clip
whose first 50 of 107 frames were the runner's own console, because the clip
started from arithmetic rather than from what was in front. On a real machine
that is two seconds of whatever happened to be there: a chat, an inbox, a
console with paths in it.

The cut is printed, with the window's name and the milliseconds removed. A take
with no focus events - every Linux demo take - keeps the start it had. A take
whose focus events never place the window before the first action is refused
rather than guessed at.

## Every step's moment is corrected for the video's clock

The video and the take's events are stamped by two different clocks, and on the
Windows take the video was about 0.8 s behind. Every shot was landing on the
moment after the click instead of the click: a guide that is subtly wrong in a
way only someone who already knows the app can see.

The offset is now measured per take rather than tuned: the build finds the frame
where the picture changes from one window to another, compares it with the focus
event that says when that happened, and moves every step's moment back by the
difference. It is printed beside the start cut, and a take with no clear change
to measure keeps the times it had - a made-up offset is worse than none.

## Smaller

- The release job no longer moves a published tag. If the version is already
  out, the run says which commit published it and publishes nothing.
- A push that changes the app under a version that is already published fails
  the linux job with the sentence that says so, rather than publishing nothing
  quietly.
- The Windows artifact carries five frames of the source at 0, 0.5, 1, 1.5 and
  2 seconds, so a clock question can be answered by looking.
