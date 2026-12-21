# Onceover 0.1.8

The clip's start is compared in the right clock, and the correction it applies
is proved to land.

## The trim floor

The clip may not open before the take's own window is on screen. That floor was
the moment the window came to the front, which the take records as an event
time, compared directly against a trim measured in the video's own milliseconds.
Two clocks, one comparison: on a capture that lags the events by a second the
floor looks generous and is not, and a Windows run produced a clip whose first
two seconds were the runner's console with the step captions drawn over it.

Every event time is now converted into the picture's clock with the measured
offset before anything is compared. A unit test pins it: an action at 3000 ms,
a 200 ms offset and a window front at 2600 ms put the floor at 2400 ms of video,
not 2600.

What that test proves is the comparison. What it does not prove is that a real
capture can no longer produce the console opening - that take has not been
reproduced, and the fix has not been seen to prevent it.

## The clock correction, measured

The proof now reports whether each step's moment lands on its action, read from
the take's own video rather than from the build's word. On the Windows take of
21 December, with a 177 ms offset measured and applied, two steps landed 1 ms
and 37 ms from the frame where their control changed, against a two-frame
allowance.
