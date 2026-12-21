# Onceover 0.1.6

The first piece of a take you can run again: `onceover replay --dir <take>`
answers whether each step still finds the control it was recorded from.

## What it does

It resolves, it does not act. For every step it looks for the control by the
name the take recorded - the control's own name, not the person's edited title,
because renaming a step is what the guide says and not what the button was
called. It reports each step as found, found by nearest match when several
controls share a name, matched with data when the name carries a value like an
invoice number, by position only when the take has no name to look for, or
missing with the window's own names listed so the person can see what changed.

The summary states the proportion: "4 of 6 resolved, 1 by position only, 1 with
no control recorded". A step that cannot be found makes the command exit
non-zero, so it can be a check as well as a report.

It does not click, it does not type, and it never starts the app: a take is a
file people send each other, and a file that names an executable turns
receiving a guide into running someone's code.

## What is not built yet

The live-window reader. This build reads a window's accessible names from a
file with `--names`, which is how the pass and its report are proven end to end
before a platform reader lands; the reader plugs in behind the same interface.
Until then the command says so rather than pretending to have looked.
