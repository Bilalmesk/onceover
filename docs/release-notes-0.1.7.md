# Onceover 0.1.7

The clock correction now does something, and the proof checks it against the
picture instead of against the build's own word.

## What was wrong

The build measured how far the event stamps run ahead of the picture, moved the
clip's trim and the steps' timeline by that much, and then looked the steps up
with the *uncorrected* event time. The two cancelled exactly: every offset produced
the same frame under a step's moment, so the correction had never done anything
since it was added. Measured, not argued - at a 240 ms offset the trim moved to
source 2398 and the step to 720 ms into the clip, and the source frame under
the step's moment stayed at 3118.

The direction is the one the clock itself measures: the offset is event time
minus video time, so the frame showing an event stamped `t` is the one at source
`t - offset`. One of the two commits that fixed this got that backwards, and the
test written when the offset was first added caught it in a single run.

## What it does now

The offset is added once, in the one place that turns an event time into a
source time, and the build prints where each step's moment lands:

    clock: step 1 sits at source 3001 ms (event 3001, offset 0 ms)

## How it is proved

`scripts/clipcheck.py --source` reads the take's own video, where the camera
never moves, and asks where the picture around the click actually changes. That
is compared with the line the build printed, to within two frames. The clip is
not used for this: the first thing that changes in a finished clip is the zoom
to the shot, which the design places before the step on purpose, so measuring
the clip measures the camera.

On a still fixture (a field, a keypress, no pointer motion): with the true
offset the step's moment sits 43 ms from the change, and forcing 240 ms of
offset moves it 283 ms away. The check says both, and the second one fails.
