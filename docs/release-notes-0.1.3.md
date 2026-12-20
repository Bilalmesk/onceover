# Onceover 0.1.3

Steps are named after the thing you touched, including the fields you type in,
and a password is never written into a take.

## What changed

- **A field you type into is named by the field itself.** A step used to say
  `Type "Acme Studios"` and nothing about where; it now says which control the
  text went into, taken from the control's own name in Windows' accessibility
  tree rather than guessed from the pixels around it. The same ask is made of
  both accessibility trees, so controls that only the newer one names - the ones
  in WinUI, in WPF and inside a browser - are named too.
- **A password is withheld, not recorded.** If either accessibility tree says a
  field holds private text, the step keeps the field's rectangle and drops the
  text, and the video blurs that rectangle. If neither tree can name a control
  at all - a page whose tree has not loaded yet, a canvas field - the text is
  withheld rather than risk it. The build says how many runs were withheld and
  why.
- **The take is the window, not a strip of the desktop beside it.** A take could
  be a few pixels wide of the window, which nobody saw because the guide crops
  to the control and only the clip draws the whole frame. The left edge is now
  measured against the pixels beside it, moved in when it is the desktop, and
  reported in the log either way.

## What it does not do yet

The full list is `docs/at-the-reveal.md`. The ones a person meets first:

- The guide, the walkthrough and the video are English, even when the window is
  in Arabic.
- The clip is silent: no narration and no music.
- Only the left edge of a take is checked; the other three are not.
