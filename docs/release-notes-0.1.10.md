# Onceover 0.1.10

The clip's picture is the frame it says it is. It was not, and that is why a
clip kept opening on the window before the take's.

## What was wrong

The card's picture was cached and reused whenever the camera had not moved. A
rectangle is a crop of a moving picture, so "the crop did not move" is not "the
image did not change": while the camera was still, the card kept the frame from
the last time it moved. On the Windows proof take the camera is still for the
first two seconds, so the clip opened on the console window that had been gone
since 1.2 s, with the step captions drawn over it, and stayed there until the
camera moved.

Everything around it was right, which is why it survived so long: the timeline
was right, the trim was right - the floor landed eight milliseconds from the
frame where the picture becomes the take's window - and the decoder had the
right frame in hand. Only the card was stale.

The cache is gone. The card is recomposited from every frame, and the build of
the take that showed the defect went from 1.75 s to 1.75 s: the cache was paying
for nothing.

A second, smaller defect was in the same loop. The frame the renderer held was
one behind the moment it asked for, because the frame's end was seeded with one
frame's length before anything was read. A clip therefore opened on the last
frame of the previous window even once the cache was gone.

## How it is known

The same Windows take, rebuilt: the clip's first frame now reads 255 against the
take's picture at 231, where before it read 32. The frame-0 and whole-card checks
that caught the defect on two runs in a row now pass on that take.

## A note for anyone with clips made before this version

Earlier versions measured the video's clock offset from the event that says the
take's window came to the front, and that event is stamped after the window has
already been drawn. On two Windows takes it was 76 ms and 277 ms late, so the
steps in a clip were placed up to a few hundred milliseconds before the action
they show. The offset is now measured at the first glyph of typing, which is in
the frame after its keystroke, and the clip check fails the run and names the
number when the offset and the picture disagree. Clips made with 0.1.9 and
earlier can be rebuilt from their takes to get the corrected timing.
