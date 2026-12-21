package main

import "testing"

// The floor under the trim is the moment the take's window came to the front,
// which the take records as an event time, and the trim itself is in the
// picture's clock. Comparing them raw is what let a clip open on the previous
// window: the floor was 1.2 s in the events' clock, the picture at 1.2 s was
// still the console, and the comparison thought it had been generous.
func TestTheTrimFloorIsInThePicturesClock(t *testing.T) {
	const (
		open  = 480.0
		first = 3000.0 // the first action, an event time
		off   = 200.0  // event time minus video time
		front = 2600.0 // the window came to the front, an event time
	)
	// The lead-in would start the clip at 2320 in the picture's clock. The
	// window's event is at 2600, which is 2400 in the picture's clock - so the
	// floor is 2400, not 2600.
	if got, want := trimStart(first, open, off, front), 2400.0; got != want {
		t.Fatalf("the trim starts at %.0f, want %.0f: the floor has to be the window's event time in the picture's clock", got, want)
	}
	// With nothing measured there is no conversion to make, and the floor is
	// the event time as it stands.
	if got, want := trimStart(first, open, 0, front), 2600.0; got != want {
		t.Fatalf("with no offset the trim starts at %.0f, want %.0f", got, want)
	}
	// The lead-in wins when it is later than the window, which is the ordinary
	// case: the clip opens a beat before the first click.
	if got, want := trimStart(first, open, off, 1000), 2320.0; got != want {
		t.Fatalf("the trim starts at %.0f, want the lead-in %.0f", got, want)
	}
	// And a take that starts at zero does not go negative.
	if got := trimStart(100, open, off, 0); got != 0 {
		t.Fatalf("the trim starts at %.0f, want 0", got)
	}
}
