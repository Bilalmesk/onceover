package redact

import (
	"image"
	"testing"

	"github.com/Bilalmesk/onceover/internal/model"
)

// A withheld run whose field is unknown hides the whole frame, and the span
// begins when the run began rather than at its last keystroke.
//
// Both halves are the difference between a rule and a promise: a blur that
// starts at the last key leaves every frame of the typing itself showing what
// was typed, and a blur around a guessed rectangle leaves the text beside it.
func TestAWithheldRunWithoutAFieldHidesTheWholeFrameFromItsStart(t *testing.T) {
	evs := []model.Event{
		{Type: "type", T: 5000, Start: 2000, Sens: true, SensWhy: "no-control", X: 40, Y: 40},
	}
	spans := Spans(evs)
	if len(spans) != 1 {
		t.Fatalf("%d spans, wanted 1", len(spans))
	}
	if !spans[0].Whole {
		t.Fatal("a withheld run with no field does not hide the whole frame")
	}
	if spans[0].Start != 2000 {
		t.Fatalf("the span starts at %.0f, wanted the run's first keystroke at 2000", spans[0].Start)
	}
	// And it runs to the end of the take when nothing follows: the text is
	// somewhere on screen and we do not know where, so it stays hidden.
	if spans[0].End != 0 {
		t.Fatalf("a withheld run with nothing after it ends at %.0f, wanted the end of the take", spans[0].End)
	}
}

// A run with a field blurs that field and nothing else.
func TestARunWithAFieldBlursTheField(t *testing.T) {
	evs := []model.Event{
		{Type: "type", T: 2000, Start: 2000, Sens: true, SensWhy: "password", Field: []int{10, 20, 100, 30}},
		{Type: "key", T: 2600, Key: "Enter"},
	}
	spans := Spans(evs)
	if len(spans) != 1 || spans[0].Whole {
		t.Fatalf("a run with a field did not blur the field alone: %+v", spans)
	}
	if want := image.Rect(10, 20, 110, 50); spans[0].Rect != want {
		t.Fatalf("the blur covers %v, wanted %v", spans[0].Rect, want)
	}
	// A password field masks its own value once the typing stops, so the blur
	// covers the run and a beat after it, not the rest of the video.
	if spans[0].End != 3500 {
		t.Fatalf("the password span ends at %.0f, wanted 1500ms after the run began", spans[0].End)
	}
}

// The case the reviewer found: a mouse move inside the beat used to cut the
// span while the typing was still going, so the tail of the password showed.
// The run's own end is in the take, so the span outlives it whatever happens
// next.
func TestAMouseMoveInsideTheBeatDoesNotCutAPasswordSpan(t *testing.T) {
	evs := []model.Event{
		{Type: "type", T: 2000, Start: 2000, End: 4000, Sens: true, SensWhy: "password", Field: []int{10, 20, 100, 30}},
		{Type: "move", T: 2600, X: 300, Y: 400},
		{Type: "click", T: 6000, X: 300, Y: 400},
	}
	spans := Spans(evs)
	if len(spans) != 1 {
		t.Fatalf("%d spans, want one", len(spans))
	}
	if spans[0].End < 5500 {
		t.Fatalf("the span ends at %.0f, before the run's own last keystroke at 4000 plus a beat", spans[0].End)
	}
}

// The run's end is not in the file any more, so a run longer than the beat is
// covered to the next thing that happened rather than to its own start plus a
// fixed 1.5 s, which would have left the end of a slow password showing.
func TestASlowPasswordRunIsCoveredToTheNextEvent(t *testing.T) {
	evs := []model.Event{
		{Type: "type", T: 2000, Start: 2000, Sens: true, SensWhy: "password", Field: []int{10, 20, 100, 30}},
		{Type: "key", T: 5200, Key: "Enter"},
	}
	spans := Spans(evs)
	if len(spans) != 1 {
		t.Fatalf("%d spans, want one", len(spans))
	}
	if spans[0].End != 5200 {
		t.Fatalf("a slow run's span ends at %.0f, wanted the next event at 5200", spans[0].End)
	}
}

// A run withheld because nothing named its control is hidden until the screen
// changes: the text is somewhere visible and stays there.
func TestAWithheldRunIsHiddenUntilTheNextClick(t *testing.T) {
	evs := []model.Event{
		{Type: "type", T: 5000, Start: 2000, Sens: true, SensWhy: "no-control"},
		{Type: "click", T: 9000, X: 10, Y: 10},
	}
	spans := Spans(evs)
	if len(spans) != 1 || spans[0].End != 9000 {
		t.Fatalf("the span ends at %+v, wanted the next click at 9000", spans)
	}
	if !spans[0].Whole {
		t.Fatal("a run with no field does not hide the whole frame")
	}
}
