# Onceover 0.1.3

The clock correction from 0.1.2 could not read the take it was written for.

## The measurement reads the take it is given

The Windows take is 684x492, and the offset measurement scaled the source to
160 pixels wide and then guessed the height from a short list of common ones.
The real height is 115, which no list had, so the build printed

    clock: the source frames are not a shape this can read (2134400 bytes)

and carried on with no correction. 0.1.2 therefore shipped the code but not the
fix: every shot was still landing on the moment after the click.

It now asks the file for its own dimensions and computes the scaled height from
them, and there is a test at 684x492 - the shape that failed - so this cannot
come back.

## The clip opens one frame after the window arrives

The start lands on the frame where the picture changes from another window to
the take's, which is the frame where it is half of each. Starting one frame
later costs a frame and removes the blend.
