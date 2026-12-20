package guide

import (
	"strings"
	"testing"
)

// The person's list is their words and their order; the geometry stays the
// take's, because the frames happened once. A saved step that no longer matches
// an action is dropped rather than invented, and the numbering follows the
// person rather than the recording.
func TestApplyEditsKeepsTheTakeAndTakesThePersonsWords(t *testing.T) {
	derived := []Step{
		{N: 1, T: 1000, Kind: "click", Title: `Click "New invoice"`, Click: [2]int{10, 20}},
		{N: 2, T: 2000, Kind: "type", Title: `Type "Acme"`, Click: [2]int{30, 40}},
		{N: 3, T: 3000, Kind: "click", Title: `Click "Save"`, Click: [2]int{50, 60}},
	}
	saved := []Row{
		{N: 1, T: 3000, Title: "Save the invoice"},
		{N: 2, T: 1000, Title: "Start a new invoice"},
		{N: 3, T: 9999, Title: "a step that never happened"},
	}
	got := ApplyEdits(derived, saved)
	if len(got) != 2 {
		t.Fatalf("kept %d steps, want the two that match an action: %+v", len(got), got)
	}
	if got[0].T != 3000 || got[0].Title != "Save the invoice" || got[0].N != 1 {
		t.Fatalf("first step is %+v, want the saved first one", got[0])
	}
	if got[1].T != 1000 || got[1].Title != "Start a new invoice" || got[1].N != 2 {
		t.Fatalf("second step is %+v, want the saved second one", got[1])
	}
	if got[0].Click != [2]int{50, 60} || got[1].Click != [2]int{10, 20} {
		t.Fatalf("the geometry moved with the words: %+v", got)
	}
	got = ApplyEdits(derived, []Row{{T: 2000}})
	if got[0].Title != `Type "Acme"` {
		t.Fatalf("an empty title wiped the step's name: %q", got[0].Title)
	}
}

// Clearing a detail clears it. A step the person renamed should not keep the
// take's old description underneath, which is the thing that reads as a bug.
func TestApplyEditsLetsAPersonClearADetail(t *testing.T) {
	derived := []Step{{N: 1, T: 1000, Title: `Type "Acme"`, Detail: "Customer field"}}
	got := ApplyEdits(derived, []Row{{T: 1000, Title: "Name the client", Detail: ""}})
	if got[0].Detail != "" {
		t.Fatalf("the old detail survived the edit: %q", got[0].Detail)
	}
	if got[0].Title != "Name the client" {
		t.Fatalf("the new title did not land: %q", got[0].Title)
	}
}

// A list that cannot be applied says which row is wrong, because "bad request"
// on a list of seven is not something a person can act on.
func TestValidEditsSaysWhichRowIsWrong(t *testing.T) {
	if err := ValidEdits(nil); err == nil {
		t.Fatal("an empty list was accepted")
	}
	rows := []Row{{T: 1000, Title: "a"}, {T: 0, Title: "b"}}
	err := ValidEdits(rows)
	if err == nil {
		t.Fatal("a step with no moment was accepted")
	}
	if !strings.Contains(err.Error(), "step 2") {
		t.Fatalf("the error does not name the row: %v", err)
	}
	err = ValidEdits([]Row{{T: 1000, Title: "a"}, {T: 2000, Title: "   "}})
	if err == nil {
		t.Fatal("a step with no name was accepted")
	}
	if !strings.Contains(err.Error(), "step 2 has no name") {
		t.Fatalf("a nameless step does not say so: %v", err)
	}
}
