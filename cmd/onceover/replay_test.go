package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Bilalmesk/onceover/internal/guide"
	"github.com/Bilalmesk/onceover/internal/model"
	"github.com/Bilalmesk/onceover/internal/replay"
)

// The person's edit changes what the guide says, not what the control was
// called. A replay has to look for the take's own name, or every step the
// person renamed reads as missing the moment they rename it.
func TestAReplayLooksForTheTakesNameNotThePersonsEdit(t *testing.T) {
	evs := []model.Event{{T: 3118, Type: "click", X: 1495, Y: 90, Name: "New invoice"}}
	row := guide.Row{N: 1, Title: "Start an invoice", T: 3118, Kind: "click"}
	if got := controlName(row, evs); got != "New invoice" {
		t.Fatalf("the replay would look for %q, want the take's own name %q", got, "New invoice")
	}
	// A take old enough to carry no name falls back to reading the title, which
	// is what the demo take does.
	row = guide.Row{N: 2, Title: `Click "Save & export"`, T: 4000, Kind: "click"}
	if got := controlName(row, evs); got != "Save & export" {
		t.Fatalf("the title fallback gave %q, want Save & export", got)
	}
	// And a step with neither is not checked rather than guessed at.
	row = guide.Row{N: 3, Title: "Start an invoice", T: 5000, Kind: "click"}
	if got := controlName(row, evs); got != "" {
		t.Fatalf("a step with no recorded name gave %q, want nothing", got)
	}
}

// The whole pass, end to end, against a take on disk: the report names the
// window's names when a step is missing, and the summary counts it.
func TestReplayReportsAMissingControlWithTheWindowsNames(t *testing.T) {
	dir := t.TempDir()
	steps := []guide.Row{
		{N: 1, Title: `Click "New invoice"`, T: 1000, Kind: "click", Click: [2]int{10, 20}},
		{N: 2, Title: `Click "Total"`, T: 2000, Kind: "click", Click: [2]int{30, 40}},
	}
	if err := os.MkdirAll(filepath.Join(dir, "out"), 0o755); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(steps)
	if err := os.WriteFile(filepath.Join(dir, "out", "steps.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	names := filepath.Join(dir, "names.json")
	if err := os.WriteFile(names, []byte(`["New invoice", "Subtotal", "Total due"]`), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := fileFinder(names)
	if err != nil {
		t.Fatal(err)
	}
	rows := steps
	var rs []replay.Step
	for _, r := range rows {
		rs = append(rs, replay.Step{N: r.N, Title: r.Title, Kind: r.Kind, Name: controlName(r, nil), Click: r.Click})
	}
	got, err := replay.Resolve(f, "Ledgerly", rs)
	if err != nil {
		t.Fatal(err)
	}
	report := replay.Report(got)
	if !strings.Contains(report, "TARGET MISSING") {
		t.Fatalf("the report does not mark the missing step:\n%s", report)
	}
	if !strings.Contains(report, "Total due") {
		t.Fatalf("the report does not list the window's names:\n%s", report)
	}
	if !strings.Contains(report, "1 of 2 resolved") {
		t.Fatalf("the summary is wrong:\n%s", report)
	}
}
