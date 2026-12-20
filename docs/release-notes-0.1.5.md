# Onceover 0.1.5

The clip is checked on its first frame, and the numbers the check depends on are
printed.

## The opening is checked on its own

The card was compared with the take's step picture as an average over the whole
clip. Two seconds of the wrong window inside a minute of the right one averages
away, which is how a clip that began on a console passed. The first frame is now
compared on its own, and a clip that opens on anything but the take's window is
a failed check rather than an average.

On the 0.1.4 take: the first frame's card reads 232.78 against the picture's
231.66. The clip that opened on the console read 57.19 against the same picture.

## The start cut and the clock are printed always

Both are printed whether the build is quiet or not. The Windows proof builds
quietly, so the two numbers a check depends on were being swallowed: the log
carried the card rectangle but not where the clip started or how far the video's
clock was behind the events. Quiet is for the window's own progress, not for the
facts the proof is made of.
