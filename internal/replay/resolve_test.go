package replay

import (
	"strings"
	"testing"
)

// fake is the capture layer's call, standing in for the live window. The
// matching rules and the report are what these tests are about; the tree walk
// belongs to the other layer.
type fake struct {
	hits  map[string][]Hit
	names []string
	calls int
}

func (f *fake) FindByName(windowTitle, name string) ([]Hit, []string, error) {
	f.calls++
	if windowTitle == "" {
		panic("asked about no window")
	}
	return f.hits[name], f.names, nil
}

// A renamed control is the case this feature exists for: the take's name finds
// nothing, and the report has to say what the window does have instead of
// leaving the person to hunt.
func TestARenamedControlIsMissingAndTheWindowSaysWhatItHas(t *testing.T) {
	f := &fake{
		hits:  map[string][]Hit{`Save & export`: {{Name: "Save & export", Rect: [4]int{900, 700, 80, 30}}}},
		names: []string{"Subtotal", "VAT 20%", "Total due", "Save draft"},
	}
	steps := []Step{
		{N: 1, Title: "Click Save & export", Kind: "click", Name: "Save & export", Click: [2]int{940, 715}},
		{N: 2, Title: "Click Total", Kind: "click", Name: "Total", Click: [2]int{1209, 594}},
	}
	got, err := Resolve(f, "Ledgerly", steps)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Status != Found {
		t.Fatalf("step 1 is %s, want found", got[0].Status)
	}
	if got[1].Status != Missing {
		t.Fatalf("step 2 is %s, want missing: %+v", got[1].Status, got[1])
	}
	report := Report(got)
	if !strings.Contains(report, "TARGET MISSING") {
		t.Fatalf("the report does not say the target is missing:\n%s", report)
	}
	for _, want := range []string{"Subtotal", "VAT 20%", "Total due"} {
		if !strings.Contains(report, want) {
			t.Fatalf("the report does not list %q among the window's names:\n%s", want, report)
		}
	}
	if !strings.Contains(report, "1 of 2 resolved") {
		t.Fatalf("the summary does not count the miss:\n%s", report)
	}
}

// Two controls with the same name is not a failure, but it is not the same as
// one either: the nearest to where the person clicked is taken and said out
// loud.
func TestTwoControlsWithTheSameNameTakeTheNearestAndSaySo(t *testing.T) {
	f := &fake{hits: map[string][]Hit{"Add": {
		{Name: "Add", Rect: [4]int{100, 100, 20, 20}},
		{Name: "Add", Rect: [4]int{600, 400, 20, 20}},
	}}}
	steps := []Step{{N: 1, Title: "Click Add", Kind: "click", Name: "Add", Click: [2]int{610, 410}}}
	got, err := Resolve(f, "Ledgerly", steps)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Status != Ambiguous {
		t.Fatalf("status is %s, want ambiguous", got[0].Status)
	}
	if got[0].Chosen.Rect[0] != 600 {
		t.Fatalf("took the control at %d, want the one at 600 nearest the click", got[0].Chosen.Rect[0])
	}
	if !strings.Contains(Report(got), "nearest match") {
		t.Fatalf("the summary does not say the match was ambiguous:\n%s", Report(got))
	}
}

// A step with a rectangle and no name is not a pass. It is what the take knew,
// used as a fallback, and reported as the weaker answer it is.
func TestAPositionOnlyMatchIsReportedAsWeaker(t *testing.T) {
	f := &fake{names: []string{"Customer", "Email"}}
	steps := []Step{{N: 1, Title: "Type the private value", Kind: "type", Control: [4]int{321, 337, 540, 40}}}
	got, err := Resolve(f, "Ledgerly", steps)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Status != ByPosition {
		t.Fatalf("status is %s, want by-position", got[0].Status)
	}
	report := Report(got)
	if !strings.Contains(report, "BY POSITION") {
		t.Fatalf("the report does not mark it as a weaker answer:\n%s", report)
	}
	if !strings.Contains(report, "0 of 1 resolved") {
		t.Fatalf("a position-only step was counted as resolved:\n%s", report)
	}
}

// A take where nothing can be looked for must not read like a clean run.
func TestATakeWithNothingToLookForSaysSo(t *testing.T) {
	got := []Result{{Step: 1, Title: "Type something", Status: NoTarget}}
	line := Summarise(got).Line()
	if !strings.Contains(line, "cannot tell you when it goes stale") {
		t.Fatalf("the summary reads like a clean run: %q", line)
	}
	// "none of them resolved" is the honest sentence; a count like "1 of 1
	// resolved" would be the dishonest one, because nothing was looked for.
	if strings.Contains(line, " of 1 resolved") || strings.Contains(line, "ok") {
		t.Fatalf("the summary counts a step it never looked for: %q", line)
	}
}

// The motivating pair, exactly as the design writes it. The rule was described
// once as "share their leading and trailing word", which this pair does not
// satisfy - the trailing words are the data. If the rule and the example ever
// disagree again, this is the test that says so.
func TestANameThatCarriesDataMatchesOnItsFirstWord(t *testing.T) {
	if !MatchName("Invoice INV-0042", "Invoice INV-0197") {
		t.Fatal("the motivating pair does not match, so the rule and the example disagree again")
	}
	// And the limits, each of which is a sentence in the design.
	for _, c := range []struct {
		recorded, live string
		want           bool
	}{
		{"INV-0042 · Invoice", "INV-0197 · Invoice", false},           // data first
		{"Invoice INV-0042 net 30", "Invoice INV-0197 net 30", false}, // more than one data token
		{"Add", "Add note", false},                                    // first word too short
		{"Invoice", "Invoice INV-0042", false},                        // a control that gained a token
		{"Invoice INV-0042", "Invoice INV-0042", false},               // identical: that is an exact match, not this rule
	} {
		if got := MatchName(c.recorded, c.live); got != c.want {
			t.Fatalf("MatchName(%q, %q) = %v, want %v", c.recorded, c.live, got, c.want)
		}
	}
}

// Through Resolve: a data-bearing name is found, and it is a warning rather
// than a plain pass, with both strings shown.
func TestADataNameIsAFoundStepAndStillAWarning(t *testing.T) {
	f := &fake{
		hits:  map[string][]Hit{},
		names: []string{"Customer", "Invoice INV-0197", "Save & export"},
	}
	steps := []Step{{N: 1, Title: "Open the invoice", Kind: "click", Name: "Invoice INV-0042", Click: [2]int{300, 200}}}
	got, err := Resolve(f, "Ledgerly", steps)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Status != WithData {
		t.Fatalf("status is %s, want matched-with-data: %+v", got[0].Status, got[0])
	}
	report := Report(got)
	if !strings.Contains(report, "MATCHED WITH DATA") {
		t.Fatalf("the report does not flag the data match:\n%s", report)
	}
	if !strings.Contains(report, "Invoice INV-0197") {
		t.Fatalf("the report does not show the name it matched:\n%s", report)
	}
	if !strings.Contains(report, "1 of 1 resolved") || !strings.Contains(report, "carries data") {
		t.Fatalf("the summary does not count it as resolved and flagged:\n%s", report)
	}
}
