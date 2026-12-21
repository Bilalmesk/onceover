# Notes from building this

Short things worth knowing that are not in the status page.

## A guard does not catch its own author

The check was given a guard so a step that could not be measured could never be
silently a pass: every step either measured, or its reason printed, and the
aggregate fails on an unexplained skip. One commit later the same file gave the
last step of every take an empty search window, because "no neighbouring step"
was written as `-1` and read as a bound. The last step of every take was
reported as "no change big enough in its own stretch" and never measured, and
the guard did not fire because the step had a printed reason.

The lesson is not that the guard was wrong. It is that a guard protects against
the mistake its author was thinking about, and the next mistake is the one
nobody was thinking about. The thing that caught this was reading the numbers
across two takes and noticing that the last step was unmeasured in both.

## The region being measured is not the region that matters

Three times in one day, and each time the statistic was fine:

- the card's picture was cached against the camera's rectangle, so the clip
  showed the window that had been gone for two seconds - the crop had not moved,
  the image had;
- a click's consequence was measured inside the control that was clicked, but a
  menu opens below its item and a dialog opens elsewhere, so two steps read "no
  change" until they were measured over the whole window;
- a type step's box was padded by 24 px, which pulled in the window's edge and
  scrollbar; with 8 px the onset moved 200 ms earlier, with 24 px it vanished.
  Unpadded, the first keystroke is exactly where the count crosses the floor.

The next statistic will have the same trap. Before tuning a threshold, check
that the pixels being counted are the pixels the action changes.
