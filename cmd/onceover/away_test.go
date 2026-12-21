package main

import (
	"testing"

	"github.com/Bilalmesk/onceover/internal/model"
)

func TestATitleThatChangesIsTheSameWindow(t *testing.T) {
	if !sameWindow("Untitled - Notepad", "*Untitled - Notepad") {
		t.Fatal("a document that was edited is not a different window, and masking it as one hides the task")
	}
	if !sameWindow("Notepad", " notepad ") {
		t.Fatal("case and padding are not a different window")
	}
	if sameWindow("Notepad", "Inbox") {
		t.Fatal("two different windows compared as one")
	}
}

func TestTheStretchesWhereAnotherWindowWasInFront(t *testing.T) {
	evs := []model.Event{
		{T: 100, Type: "focus", Title: "Console"},
		{T: 200, Type: "focus", Title: "Untitled - Notepad"},
		{T: 300, Type: "click", X: 1, Y: 1},
		{T: 400, Type: "focus", Title: "Inbox"},
		{T: 900, Type: "focus", Title: "*Untitled - Notepad"},
		{T: 950, Type: "key"},
	}
	got := awaySpans(evs, "Untitled - Notepad", 1000)
	if len(got) != 2 {
		t.Fatalf("found %d stretches, want 2: %v", len(got), got)
	}
	// The console before the window appeared, and the inbox in the middle.
	if got[0] != [2]int64{100, 200} {
		t.Fatalf("the first stretch is %v, want the console before the window: {100 200}", got[0])
	}
	if got[1] != [2]int64{400, 900} {
		t.Fatalf("the middle stretch is %v, want the inbox from 400 to 900", got[1])
	}
	// And nothing is masked when the window is in front the whole time.
	if got := awaySpans([]model.Event{{T: 100, Type: "focus", Title: "Untitled - Notepad"}, {T: 900, Type: "key"}}, "Untitled - Notepad", 1000); len(got) != 0 {
		t.Fatalf("a take that never leaves its window has %v to mask", got)
	}
}
