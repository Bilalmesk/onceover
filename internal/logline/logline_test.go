package logline

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The harness reads these lines to decide whether a take is the window it says
// it is. The harness is Python and the lines are Go, so they cannot share a
// string: this test reads the harness's patterns and matches them against the
// lines this package prints, and a drift between the two fails here rather than
// in a run. The line that made this package necessary was a card geometry
// nobody printed: the script asked for it, found nothing, and threw "the build
// did not say where the card is" on a build that was fine.
func TestTheHarnessFindsTheseLines(t *testing.T) {
	raw, err := os.ReadFile("../../scripts/clipcheck.py")
	if err != nil {
		t.Fatalf("the harness that reads these lines is not where it was: %v", err)
	}
	// The patterns live in one dict in the harness: "drawn": r"...".
	entry := regexp.MustCompile(`"(drawn|cut|card)":\s*r"([^"]+)"`)
	patterns := map[string]*regexp.Regexp{}
	for _, m := range entry.FindAllStringSubmatch(string(raw), -1) {
		re, err := regexp.Compile(m[2])
		if err != nil {
			t.Fatalf("the harness's %s pattern does not compile: %v", m[1], err)
		}
		patterns[m[1]] = re
	}
	if len(patterns) == 0 {
		t.Fatal("the harness has no log patterns: either the checks moved or this test is looking in the wrong place")
	}

	lines := map[string]string{
		"card":  Card(686, 492, 686, 492, 30, 30, 746, 552),
		"drawn": Drawn([4]int{47, 40, 686, 493}, [4]int{40, 40, 700, 500}),
		"cut":   Cut("Notepad", [4]int{48, 40, 684, 492}, [4]int{47, 40, 686, 493}),
	}
	for name, line := range lines {
		re, ok := patterns[name]
		if !ok {
			t.Fatalf("the harness has no pattern for %s, so nothing in a run checks it: %q", name, line)
		}
		if !re.MatchString(line) {
			t.Fatalf("the harness looks for %q and the app prints %q", re.String(), line)
		}
	}
	// And no pattern is left looking for a line nobody prints.
	for name, re := range patterns {
		if _, ok := lines[name]; !ok {
			t.Fatalf("the harness has a %s pattern (%q) that this package does not produce", name, re.String())
		}
	}
	// The workflow may still read lines of its own; if it does, they are held to
	// the same rule.
	if wf, err := os.ReadFile("../../.github/workflows/ci.yml"); err == nil {
		pat := regexp.MustCompile(`\[regex\]::Match(?:es)?\(\$log, '([^']+)'\)`)
		for _, m := range pat.FindAllStringSubmatch(string(wf), -1) {
			re, err := regexp.Compile(m[1])
			if err != nil {
				t.Fatalf("the workflow's pattern %q does not compile: %v", m[1], err)
			}
			hit := false
			for _, line := range lines {
				if re.MatchString(line) {
					hit = true
				}
			}
			if !hit {
				t.Fatalf("the workflow greps %q, which no line in this package produces: that check cannot pass", re.String())
			}
		}
	}
}

// The scale line is what turns "this clip looks soft" into a number per step.
func TestScaleSaysEnlargedOrNot(t *testing.T) {
	enlarged := Scale(3, [4]int{100, 100, 298, 213}, 684, 492, 684.0/298.0)
	if !strings.Contains(enlarged, "scale 2.30 (enlarged)") {
		t.Fatalf("a crop smaller than its card is not reported as enlarged: %s", enlarged)
	}
	oneToOne := Scale(1, [4]int{0, 0, 684, 492}, 684, 492, 1)
	if !strings.Contains(oneToOne, "scale 1.00 (1:1)") {
		t.Fatalf("a crop the size of its card is not reported as 1:1: %s", oneToOne)
	}
}
