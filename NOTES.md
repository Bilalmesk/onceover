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
