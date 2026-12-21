//go:build windows

package events

import "testing"

// A step's moment is when its first input landed, for every kind of step. A
// typing run used to be stamped with the last keystroke, because one field
// served both the run's start and the idle timeout, and the last keystroke
// won. Twelve characters of typing is about 300 ms, which is how far every
// type step's moment sat from the first character on the picture.
func TestATypingRunIsStampedAtItsFirstKeystroke(t *testing.T) {
	r := &Recorder{}
	r.typing = []rune("invoice 4821")
	r.typeStart = 1500 // the first key
	r.typeAt = 1820    // the last one, which the idle flush still needs
	r.typeX, r.typeY = 10, 20

	r.flushTypingLocked()

	if len(r.ev) != 1 {
		t.Fatalf("flushed %d events, want one", len(r.ev))
	}
	if got := r.ev[0].T; got != 1500 {
		t.Fatalf("the run is stamped at %d, want the first keystroke at 1500", got)
	}
	if r.ev[0].Text != "invoice 4821" {
		t.Fatalf("the text is %q", r.ev[0].Text)
	}
	if r.typeAt != 1820 {
		t.Fatal("flushing must not disturb the last-keystroke stamp the idle check reads")
	}
}

// And a second run after a flush starts its own clock rather than inheriting
// the first one's, or every run after the first would be stamped too early.
func TestASecondRunStartsItsOwnClock(t *testing.T) {
	r := &Recorder{}
	r.typing = []rune("one")
	r.typeStart = 1000
	r.typeAt = 1100
	r.flushTypingLocked()

	r.typing = []rune("two")
	r.typeStart = 3000
	r.typeAt = 3100
	r.flushTypingLocked()

	if len(r.ev) != 2 {
		t.Fatalf("flushed %d events, want two", len(r.ev))
	}
	if r.ev[0].T != 1000 || r.ev[1].T != 3000 {
		t.Fatalf("the runs are stamped at %d and %d, want 1000 and 3000", r.ev[0].T, r.ev[1].T)
	}
}
