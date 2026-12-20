# Onceover 0.1.4

0.1.2 shipped a correction that could not read the take it was written for, and
said so in a log line it then ignored. This release fixes the reading and, more
importantly, stops that from being possible.

## A clock that cannot be measured is a failed build

The build printed

    clock: the source frames are not a shape this can read (2134400 bytes)

and carried on with no correction. The run was green, the release went out, and
a feature that did nothing shipped as if it worked.

A source that is present and cannot be read is now a failure: the build stops
and says `clock: ...`. The legitimate case - a take with no window change to
measure - is separate and still passes, because there is nothing wrong with it.

## The measurement reads the take it is given

It scaled the source to 160 pixels wide and guessed the height from a short
list of common ones. The Windows take is 684x492, so the height is 115, which no
list had. It now asks the file for its own dimensions, with a test at 684x492 -
the shape that failed - and a test that a build whose clock cannot be read
fails rather than printing and continuing.

## Also in this release

- The clip opens one frame after the take's window arrives, not on the frame
  where it is half of each.
- The version check fails on a push to main and warns on a pull request, so two
  branches are not pushed onto the same number by a check meant for main.
