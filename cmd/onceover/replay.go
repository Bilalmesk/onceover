package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Bilalmesk/onceover/internal/guide"
	"github.com/Bilalmesk/onceover/internal/model"
	"github.com/Bilalmesk/onceover/internal/project"
	"github.com/Bilalmesk/onceover/internal/replay"
)

// cmdReplay answers one question about a take: do its steps still find what
// they found when they were recorded.
//
// It does not click, and it does not type. Resolution is the whole of this
// slice: it touches nothing, it is safe on a machine with real work on it, and
// it is already the answer to "which step stopped working".
func cmdReplay(args []string) {
	fs := flag.NewFlagSet("replay", flag.ExitOnError)
	dir := fs.String("dir", "", "the take directory")
	window := fs.String("window", "", "the window title the take is about (default: from the take)")
	names := fs.String("names", "", "a JSON file of the window's accessible names, for proving the pass without a platform reader")
	asJSON := fs.Bool("json", false, "the report as JSON")
	_ = fs.Parse(args)
	if *dir == "" {
		fmt.Fprintln(os.Stderr, "onceover replay: --dir is required")
		os.Exit(2)
	}
	p, err := project.Open(*dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "onceover replay: %v\n", err)
		os.Exit(1)
	}
	rows, err := guide.LoadSteps(p)
	if err != nil {
		fmt.Fprintf(os.Stderr, "onceover replay: this take has no steps: %v\n", err)
		os.Exit(1)
	}
	if *names == "" {
		fmt.Fprintln(os.Stderr, "onceover replay: no finder yet - this build can read a window's names from a file with --names, and the platform reader is the next piece")
		os.Exit(2)
	}
	f, err := fileFinder(*names)
	if err != nil {
		fmt.Fprintf(os.Stderr, "onceover replay: %v\n", err)
		os.Exit(1)
	}
	steps := make([]replay.Step, 0, len(rows))
	for _, r := range rows {
		steps = append(steps, replay.Step{
			N: r.N, Title: r.Title, Kind: r.Kind,
			Name: controlName(r, p.Events), Click: r.Click, Control: r.Control,
		})
	}
	title := *window
	if title == "" {
		title = "the take's window"
	}
	results, err := replay.Resolve(f, title, steps)
	if err != nil {
		fmt.Fprintf(os.Stderr, "onceover replay: %v\n", err)
		os.Exit(1)
	}
	if *asJSON {
		b, _ := json.MarshalIndent(results, "", "  ")
		fmt.Println(string(b))
	} else {
		fmt.Print(replay.Report(results))
	}
	// A step that cannot be found is the thing this exists to say, so it is a
	// failure of the run as well as a line in the report.
	if s := replay.Summarise(results); s.Missing > 0 {
		os.Exit(1)
	}
}

// controlName is what the take recorded as the control's own name, which is
// the thing a replay has to look for. It comes from the take's own event at the
// step's moment first, because that survives the person renaming the step -
// their edit is what the guide says, not what the control was called. Only a
// take old enough to carry no name at all falls back to reading the title.
func controlName(r guide.Row, evs []model.Event) string {
	for _, e := range evs {
		if e.T == r.T && strings.TrimSpace(e.Name) != "" {
			return strings.TrimSpace(e.Name)
		}
	}
	t := r.Title
	for _, prefix := range []string{`Click "`, `Type "`} {
		if len(t) > len(prefix) && t[:len(prefix)] == prefix && t[len(t)-1] == '"' {
			return t[len(prefix) : len(t)-1]
		}
	}
	return ""
}

// fileFinder reads a window's accessible names from a JSON file: a list of
// names, or a map of window title to list. It exists so the resolution pass and
// its report can be proven end to end before a platform reader lands - it is a
// stand-in, and it is named like one.
func fileFinder(path string) (replay.Finder, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var list []string
	if err := json.Unmarshal(b, &list); err == nil {
		return &mapFinder{names: map[string][]string{"": list}}, nil
	}
	var byWindow map[string][]string
	if err := json.Unmarshal(b, &byWindow); err != nil {
		return nil, fmt.Errorf("%s is neither a list of names nor a map of window to names: %w", filepath.Base(path), err)
	}
	return &mapFinder{names: byWindow}, nil
}

type mapFinder struct{ names map[string][]string }

func (m *mapFinder) FindByName(windowTitle, name string) ([]replay.Hit, []string, error) {
	all, ok := m.names[windowTitle]
	if !ok {
		all = m.names[""]
	}
	var hits []replay.Hit
	for _, n := range all {
		if n == name {
			hits = append(hits, replay.Hit{Name: n})
		}
	}
	return hits, all, nil
}
