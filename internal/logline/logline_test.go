package logline

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The build script greps these lines. If a line and a pattern drift apart, the
// run goes red on a build that worked - so the patterns are read out of the
// script and matched against the lines here, and a drift is a test failure.
func TestTheScriptFindsTheseLines(t *testing.T) {
	raw, err := os.ReadFile("../../.github/workflows/ci.yml")
	if err != nil {
		t.Fatalf("the script that reads these lines is not where it was: %v", err)
	}
	// Every place the script asks the log a question.
	pat := regexp.MustCompile(`\[regex\]::Match(?:es)?\(\$log, '([^']+)'\)`)
	var patterns []*regexp.Regexp
	for _, m := range pat.FindAllStringSubmatch(string(raw), -1) {
		re, err := regexp.Compile(m[1])
		if err != nil {
			t.Fatalf("the script's pattern %q does not compile: %v", m[1], err)
		}
		patterns = append(patterns, re)
	}
	if len(patterns) == 0 {
		t.Fatal("the script greps no log line: either the checks moved or this test is looking in the wrong place")
	}

	lines := map[string]string{
		"the card":  Card(686, 492, 686, 492, 30, 30, 746, 552),
		"the drawn": Drawn([4]int{47, 40, 686, 493}, [4]int{40, 40, 700, 500}),
		"the cut":   Cut("Notepad", [4]int{46, 40, 686, 492}, [4]int{47, 40, 686, 493}),
	}
	used := map[string]bool{}
	for name, line := range lines {
		var hit []string
		for _, re := range patterns {
			if re.MatchString(line) {
				hit = append(hit, re.String())
				used[re.String()] = true
			}
		}
		switch len(hit) {
		case 0:
			t.Fatalf("nothing in the script reads %s, so a run cannot check it: %q", name, line)
		case 1:
		default:
			t.Fatalf("%s is read by %d patterns (%s): %q", name, len(hit), strings.Join(hit, " | "), line)
		}
	}
	// And no pattern is left reading a line nobody prints.
	for _, re := range patterns {
		if !used[re.String()] {
			t.Fatalf("the script greps %q, which no line in this package produces: that check cannot pass", re.String())
		}
	}
}
