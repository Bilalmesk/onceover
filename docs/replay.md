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
4. If none match, the step fails as `target-missing`, and the report lists
   every accessible name in the window, not a guess at a near match: the
   capture layer returns facts, and the replay decides what looks close.
   "Not found" alone sends a person hunting; a guess at the near match teaches
   them the tool is unreliable.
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

A step with no expectation is reported as `ran, not checked`, never as a pass,
and the summary states the proportion out loud: "6 steps, 4 checked and
passing, 1 not checked, 1 target missing". A take where nothing is checkable
says so plainly - that take cannot tell you when it goes stale - and in the
window it reads as a warning, not a green line.

## What a step can come back as

| status | meaning | counted as |
| --- | --- | --- |
| `found` | one control, matched by name | resolved |
| `ambiguous` | several matched; the nearest to the recorded point was taken, and said so | resolved, flagged |
| `matched-with-data` | matched on the leading and trailing words; the difference may be data | resolved, flagged |
| `by-position` | no name matched, so the recorded rectangle is where it was, not where it is | **not** resolved |
| `missing` | nothing matched, and the window's names are listed | not resolved |
| `no-target` | the take recorded no control for this step | not checked |

Only the first counts as a plain pass. `by-position` is deliberately not
resolved: it is what the take knew, not what the window says, and a fallback
that counts as a pass is how a renamed button goes unnoticed for a year.

## Names that carry data

A control called `Invoice INV-0042`, or a row named after a customer, will never
match its own recorded name on a replay. Every step that touches one would read
as missing, and a report that cries missing on healthy steps is worse than no
report.

So the matcher has a second rule, and only one:

**Same first word, one token of difference.** Split both names on whitespace.
A recorded name matches a live name when they have the same first word (three
characters or more, case-insensitively), each name is exactly two tokens long,
and the second tokens differ. `Invoice INV-0042` matches `Invoice INV-0197`:
same first word, two tokens each, and the second is the data.

That is the rule the example above needs, and the example is the motivating
case, so the rule changed rather than the example. An earlier draft said "share
their leading and trailing word", which the example does not satisfy - the
trailing words are `INV-0042` and `INV-0197` and they are the data, not the
stable part. Describing it loosely would have produced tests written against the
loose description and a feature that fails the one case it exists for.

The limit, stated plainly rather than discovered by a user:

- Data first (`INV-0042 · Invoice`) does not match: the first words differ. It
  reports missing, with the recorded name and every name in the window.
- More than one data token (`Invoice INV-0042 net 30`) does not match: the name
  is longer than two tokens. Reported missing rather than guessed at.
- A first word shorter than three characters does not match, because "Add" and
  "Add note" would collide.
- A recorded name that is one token does not match a live name that is two. A
  control that gained a token is a different control, and a person should see it
  rather than have it matched quietly.
- Two live controls that both satisfy the rule is the ambiguous case again: the
  nearest to the recorded point is taken and the report says so.
- A take recorded before this rule existed behaves exactly as it does now: exact
  and case-insensitive matches, and misses where the name carries data.

What a person does about a step that reports `matched-with-data`: nothing, if the
step still does what it says. If the step is genuinely stale, the miss and the
name list tell them which control went; if the name only changed its data, the
warning is the signal that this step's target is data-bearing and will keep
warning. That is the honest shape of it: the tool can say which step it is
unsure about, and it cannot decide for the person whether the difference
matters.

## replay.json is a share surface

A take gets sent to a colleague. `replay.json` holds the value typed into each
field, and a client name, an invoice number or an email address is an ordinary
field value that a person would not expect to travel in a file they were told
was a guide.

So it follows the rule the clip already follows: whatever the take hides in
the recording is hidden here too, decided once, by the same decision, not by a
second one that can drift. Sensitive fields are withheld today; the rule is
written against the take's own hiding, not against a list maintained here.

And a withheld value says so. `{"value": null, "hidden": "sensitive"}` is not
the same fact as `{"value": ""}`, which means the field was empty: the first
tells the reader the tool knows something it is not saying, the second tells
them there was nothing there. A report that renders both as a blank teaches
people to trust a blank.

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
- **A take never carries a launch instruction.** A take is a file people send
  each other; a field naming an executable turns receiving a guide into running
  someone's code. The clip and the guide are data. If a person ever wants the
  replay to open the app, it is a setting they write on their own machine, never
  a field that arrives in a file.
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
// with their current rectangles in capture pixels, and every accessible name
// in the window - not a near match, all of them, on every call.
type Hit struct{ Name string; Rect [4]int; Role string }
func FindByName(title, name string) (hits []Hit, names []string, err error)
```

The full `names` list is what makes the report useful rather than a dead end,
and it is the same tree walk they already do for labels. It is returned on
every call, not only on a miss, so the replay can show what appeared and went
without a second question. Everything else in
this design - the matching rule, the expectations, the report - is product
surface and mine.

Until that call exists, the first slice can be proven on the Linux demo take
through the same interface with an X11 implementation, which is what the demo
capture already uses.

## Decided in review

1. The name-diff is the primary signal, split into names that appeared and
   names that went. A step fails when an expected name is missing or an
   expected-to-go name is still there; names nobody expected are reported,
   never failed.
2. A step with no expectation warns, and the summary gives the proportion. A
   take with nothing checkable says so plainly.
3. The replay never starts the app, and the take format never carries a launch
   instruction.
4. `replay.json` hides what the take hides, and says when it hid something.
