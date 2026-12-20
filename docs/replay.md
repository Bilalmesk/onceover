# A take you can run again

A design, for review before any code.

## What it is

A take that can be replayed against the live app, so the question "is this
guide still true?" has an answer that is not "read it and hope".

The replay resolves each step's target, performs the action, and checks the
state it expected. The output is a list: step 1 still works, step 4 no longer
finds "New invoice". Rebuilding the clip and the guide from that run is a
consequence, not the point.

What it is not: a scheduler, a CI integration, a diff view of two runs, or a
test framework. One take, replayed on this machine, when a person asks for it.

## What the take already carries

`steps.json`, one row per step:

| field | what it is | who wrote it |
| --- | --- | --- |
| `t` | the moment in the recording | the take |
| `kind` | click, type | the take |
| `click` | where the pointer was, source pixels | the take |
| `control` | the rectangle of the field typed into | the take |
| `title`, `detail` | what the step is called, in the person's words | the take, then the person |
| `n` | its place in the person's order | the person |

and in `events.jsonl` behind each step, the control's own accessible `name`,
which is the part that survives a window moving or a screen changing size.
That is not a description of a recording. It is a script with the words
missing for what each line expects to see.

## How a target is found again

1. Ask the live accessibility tree for the controls in the window whose title
   matches the take's app window.
2. Match by accessible name, exactly first, then case-insensitively.
3. If several match, take the one nearest the recorded `click` point, and say
   in the report that it was ambiguous and which one it chose.
4. If none match, the step fails as `target-missing`, and the report says what
   names the window does have that are close, because "not found" alone sends
   a person hunting.
5. The rectangle is a fallback only: a match by rectangle alone is reported as
   `target-by-position`, which is a warning rather than a pass. A control that
   has been renamed is exactly the failure this feature exists to find, and a
   rectangle match would hide it.

## What "expected state" means

This is the hard question, so it gets the plain answer: **the replay does not
try to know the app's state. It records a few observable consequences of each
step, chosen because they are cheap, stable and reviewable, and it says which
ones it has.**

Three signals, per step, in the order they are trusted:

1. **The value of the field that was typed into.** For a `type` step, the
   control that was typed into should hold the recorded text. This is exact,
   it is what the person saw, and it needs nothing but the accessibility tree.
   Not recorded for fields the take marked sensitive.

2. **The names that appeared and disappeared in the window.** Before the
   action, take the set of accessible names in the app window; after it, take
   it again. The difference is a small set of strings - "No invoices yet" goes,
   "INV-0042" arrives - and it is the closest thing to "what this step did"
   that does not involve pixels. A replay passes this check if the names that
   appeared before appear again, and the names that disappeared are gone. Names
   that are new and were not expected are reported, not failed: apps add
   timestamps and counters, and a check that fails on those is a check people
   turn off.

3. **A coarse fingerprint of the control's region**, 16×16 luminance, only for
   steps with neither of the above - a click that opens a panel whose title is
   not in the tree, say. It tolerates a theme change and catches "nothing
   happened". It is the weakest signal and the report says so when it is the
   only one that ran.

Each step's expectations are written into `replay.json` beside `steps.json`,
as a short explicit list a person can read:

```json
{"t": 3118, "expect": [
  {"kind": "names-appeared", "names": ["Customer", "Invoice number", "LINE ITEMS"]},
  {"kind": "names-gone", "names": ["No invoices yet"]}
]}
```

Opaque blobs are what make this kind of feature un-reviewable. A list of
strings is something a person can look at and say "no, that is not what that
step does".

A step with no expectation is reported as `ran, not checked`, never as a pass.
The summary counts them separately: "6 steps, 4 checked and passing, 1 not
checked, 1 target missing".

## What the first slice is

**Resolution only, no actions.** `onceover replay --dir <take> --dry-run`
walks the steps, resolves every target in the live app, and reports:

```
step 1  Click "New invoice"        ok, found by name
step 2  Type "Acme Studios"        ok, found by name
step 3  Type the private value     skipped, the field was not recorded as a control
step 4  Click "Total"              TARGET MISSING - the window has "Subtotal", "VAT 20%", "Total due"
summary: 3 of 4 resolved, 1 missing
```

This is the whole of "does this take still run, and where does it stop" for a
renamed button, it touches nothing, and it is safe to run on a machine with
real work on it. It is also the smallest thing that can be wrong, which makes
it the right first thing to build.

Performing the actions is the second slice, and it needs a decision that is
not mine: replaying a take that types "1200" into a live app creates a real
invoice. So actions run only when the person asks for them explicitly, the
take says what it will do first ("this will type into 4 fields and click
Save"), and a step whose target is missing stops the run rather than clicking
something else.

## Safety

- Nothing runs without the person starting it, and nothing runs on a schedule.
- A replay refuses to start unless a window whose title matches the take is on
  screen. The wrong window is not a near miss.
- A missing target stops the run. The replay never clicks blind, never falls
  back to the recorded rectangle without saying so, and never types into a
  field the take marked sensitive.
- The stop key that ends a recording ends a replay.
- Every run writes its report to the take's folder, so a person can see what
  changed since last time without a diff view: the reports are the history.

## What this cannot do, and will say so

- Apps that do not expose their controls to the accessibility tree. The
  replay then falls back to rectangles, which is the weakest signal, and the
  report says so on every step.
- Steps whose effect is invisible to all three signals - a step that only
  changes something in another window. Those are reported as not checked.
- Timing. A control that appears after a spinner needs a wait; the first
  slice waits a bounded second and reports `target-missing (waited 1s)` rather
  than hanging.
- Anything about the person's intent. If a button was renamed but still does
  the same thing, the replay says the target is missing, which is true and
  useful; it cannot know the new button is the same button.

## What I would build, in order

1. `--dry-run` resolution and the report, on one take, on this machine.
2. Expectations recorded at build time for new takes: the typed value and the
   names that changed, written to `replay.json` as the short explicit list.
3. Actions, behind the confirmation the person sees first.
4. Rebuilding the clip and the guide from a successful replay, which is the
   same code path as recording a new take.

## What this needs from the capture layer

The resolver asks the live accessibility tree a question, and that reader is
not mine to build. What I need, in the capture and accuracy layer's terms:

```go
// FindByName returns the controls in the window whose title matches title,
// whose accessible name matches name (exact first, then case-insensitive),
// with their current rectangles in capture pixels and the window's own list of
// names for a miss.
type Hit struct{ Name string; Rect [4]int; Role string }
func FindByName(title, name string) (hits []Hit, names []string, err error)
```

The `names` on a miss is what makes the report useful rather than a dead end,
and it is the same tree walk they already do for labels. Everything else in
this design - the matching rule, the expectations, the report - is product
surface and mine.

Until that call exists, the first slice can be proven on the Linux demo take
through the same interface with an X11 implementation, which is what the demo
capture already uses.

## Open questions for the review

1. Is the name-diff the right primary signal, or would the person rather see
   only the typed value and a pixel fingerprint? The name-diff is the one that
   catches a renamed button, which is the case that matters.
2. Should a step with no expectation be a warning or a failure? I would warn.
3. Does the replay need to run the app itself, or is it always "start the app,
   then replay"? Starting it means knowing how it was started, which the take
   does not record today; recording it is a change to the take format and the
   other agent's file.
