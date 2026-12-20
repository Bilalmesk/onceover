package main

import (
	"testing"

	"github.com/Bilalmesk/onceover/internal/model"
)

// The take from the failing Windows run, as its own events read: the runner's
// console is in front at 402 ms, Notepad at 2002 ms, and the first click is at
// 2238 ms. The clip must start at 2002, not at the first click minus the lead.
func TestTheClipStartsWhenTheTakesWindowComesToTheFront(t *testing.T) {
	base := int64(1766250000000)
	evs := []model.Event{
		{T: base + 402, Type: "focus", Title: `C:\ProgramData\GitHub\HostedComputeAgent\hosted-compute-agent`},
		{T: base + 2002, Type: "focus", Title: "Untitled - Notepad"},
		{T: base + 2217, Type: "move"},
		{T: base + 2238, Type: "click", X: 10, Y: 10, Button: 1},
		{T: base + 3202, Type: "focus", Title: "*Untitled - Notepad"},
		{T: base + 3340, Type: "type", Text: "invoice 4821"},
	}
	rel := model.Relative(evs, base, 6208)
	from, name, err := windowFront(rel)
	if err != nil {
		t.Fatal(err)
	}
	if from != 2002 {
		t.Fatalf("the clip would start at %d ms, want 2002 where Notepad came to the front", from)
	}
	if name != "Untitled - Notepad" {
		t.Fatalf("the window is %q, want the one the first click landed in", name)
	}
}

// A take with no focus events at all - the Linux demo capture - has no evidence
// either way and keeps the start it always had. It must not be refused.
func TestATakeWithNoWindowEvidenceKeepsItsStart(t *testing.T) {
	evs := model.Relative([]model.Event{
		{T: 1000, Type: "click", X: 1, Y: 2, Button: 1},
		{T: 2000, Type: "type", Text: "x"},
	}, 0, 3000)
	from, name, err := windowFront(evs)
	if err != nil {
		t.Fatalf("a take with no focus events was refused: %v", err)
	}
	if from != 0 || name != "" {
		t.Fatalf("got %d, %q, want no boundary", from, name)
	}
}

// Focus events that only ever name other windows is the case the rule exists
// for, and it is a refusal: a take that cannot produce a clean clip must fail
// loudly rather than ship a plausible one.
func TestATakeWhoseWindowNeverComesToTheFrontIsRefused(t *testing.T) {
	// Titled focus events, but the first one is after the action: the take
	// cannot say which window the click landed in, so it must not guess.
	evs := model.Relative([]model.Event{
		{T: 500, Type: "click", X: 1, Y: 2, Button: 1},
		{T: 900, Type: "focus", Title: "Somebody's inbox"},
	}, 0, 2000)
	from, name, err := windowFront(evs)
	if err == nil {
		t.Fatalf("no refusal; got %d, %q", from, name)
	}
}
