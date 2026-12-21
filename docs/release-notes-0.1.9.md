# Onceover 0.1.9

A clip no longer shows anything but the take's own window.

## What was wrong

The opening was enforced and the middle was not. If a person alt-tabbed to their
inbox mid-recording and came back, the clip contained their inbox. The product's
promise is that a clip is about one window; that was true of the first frame and
of nothing else.

## What it does now

The take's focus events say which window was in front, so the stretches where it
was not are known. Those frames are covered - a flat surface in the card's place,
with the step's caption still on it - rather than cut, because cutting would
invalidate the clock every step, caption and zoom is placed on, and a clip that
jumps reads as a mistake. The person is told what was covered:

    masked: 36 frames (1.5s) where another window was in front

A window whose title changes is still the same window: Notepad's "Untitled -
Notepad" becomes "*Untitled - Notepad" on the first keystroke, and treating that
as a different window would cover the task itself. A take that never names its
window masks nothing, because there is nothing to compare against.

## What is not covered yet

The guide's pictures. A step whose screenshot falls inside a covered stretch
still shows what was on screen at that moment. The same spans are known at that
point in the build, so it is a small piece of work rather than a design problem,
but it is not done here.
