# Onceover 0.1.10

Three releases in one: everything since 0.1.7. A clip's opening is the take's own
window, its middle is covered where another window was in front, its picture is
the frame the timeline asked for, and its steps land on the actions they show.

## The steps were up to a few hundred milliseconds early

Every step's moment is converted from the event clock into the video's clock with
a measured offset. That offset was measured from the event that says the take's
window came to the front, and that event is stamped after the window has already
been drawn - on two Windows takes it was 76 ms and 277 ms late. What was being
subtracted from every step was the notification's lateness, not the video's, so
the steps sat early by that much.

The offset is now measured at the first glyph of typing, which is in the frame
after its keystroke. On the take that showed the defect it measures 0 ms where
the window switch said 277. The clip check fails the run and names the number
when the offset and the picture disagree, instead of failing three steps
separately for one wrong number.

If you have clips made with 0.1.9 or earlier, their steps can be a few hundred
milliseconds early. Rebuilding from the take corrects it.

## The clip's picture is the frame it says it is

The card's picture was cached and reused whenever the camera had not moved. A
rectangle is a crop of a moving picture, so "the crop did not move" is not "the
image did not change": while the camera was still, the card kept the frame from
the last time it moved. On the Windows proof take the camera is still for the
first two seconds, so the clip opened on the console window that had been gone
since 1.2 s, with the step captions drawn over it, and stayed there until the
camera moved.

The cache is gone, and the frame the renderer holds is the one containing the
moment it asked for rather than one before it. Proved on the same take: frame 0
now reads 255 against the take's picture at 231, where it read 32 before.

## The middle of a clip is covered, not cut

The opening was enforced and the middle was not: if a person switched to their
inbox mid-recording and came back, the clip contained their inbox. The take's
focus events say which window was in front, so the stretches where it was not are
covered with a flat surface while the step's caption stays on it. The person is
told what was covered:

    masked: 36 frames (1.5s) where another window was in front

Cutting was rejected on purpose: every measurement in the product is in source
milliseconds, so cutting would invalidate the clock the steps, captions and zoom
are placed on, and a clip that jumps reads as a mistake rather than as an edit.
A window whose title changes is still the same window - Notepad's "Untitled -
Notepad" becomes "*Untitled - Notepad" on the first keystroke - and a take that
never names its window masks nothing.

Not covered: the guide's pictures. A step whose screenshot falls inside a covered
stretch still shows what was on screen at that moment.

## The clip starts in the picture's clock, not the events'

The clip may not open before the take's window is on screen. That floor was an
event time compared directly against a trim measured in the video's own
milliseconds - two clocks, one comparison - and on a Windows capture that lagged
the events it produced a clip whose first two seconds were the runner's console.
Every event time is converted into the picture's clock before anything is
compared.

## What a step's moment is checked against

The build reports where each step lands, and the clip check reads the take's own
video to see where the picture actually changes. Three things had to be right for
that to mean anything:

- A click's consequence is usually not inside the control that was clicked: a
  menu opens below its item, a button opens a dialog elsewhere. Clicks are
  measured over the whole window; typing keeps the field's own rectangle, with no
  padding, because padding pulled in the window's edge and moved the onset 200 ms.
- A consequence that arrives late is reported as late with its number, counted
  separately, and only fails past a second - a cold dialog took 600, 626 and 867
  ms on three takes, and a menu opens in 11 to 15 ms.
- Typing ramps rather than jumps, and at 24 fps the changed-pixel count drops to
  0 between keystrokes. The onset is the first frame that arrives with a glyph's
  worth of change and is still there two frames later, which finds the first
  keystroke and ignores a blinking caret.

## How it is known

The same Windows take, rebuilt, is checked against the take's own video rather
than the clip's (whose first change is the zoom to the shot): every step's moment
against the frame where its action shows, the offset the picture implies against
the one the build used, and the covered stretches against the frames they cover.
