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
	// And it ends: a whole-frame blur that never stops hides the rest of the
	// video, which is a different way of losing the take.
	if spans[0].End <= 5000 || spans[0].End > 7000 {
		t.Fatalf("the whole-frame span ends at %.0f, wanted just after the run at 5000", spans[0].End)
	}
}

// A run with a field blurs that field and nothing else.
func TestARunWithAFieldBlursTheField(t *testing.T) {
	evs := []model.Event{
		{Type: "type", T: 5000, Start: 2000, Sens: true, SensWhy: "password", Field: []int{10, 20, 100, 30}},
	}
	spans := Spans(evs)
	if len(spans) != 1 || spans[0].Whole {
		t.Fatalf("a run with a field did not blur the field alone: %+v", spans)
	}
	if want := image.Rect(10, 20, 110, 50); spans[0].Rect != want {
		t.Fatalf("the blur covers %v, wanted %v", spans[0].Rect, want)
	}
}
