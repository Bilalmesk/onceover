// Package replay answers one question about a take: do its steps still find
// what they found when they were recorded.
//
// It does not click. Resolution is the whole of the first slice - it touches
// nothing, it is safe on a machine with real work on it, and it is already the
// answer to "which step stopped working".
package replay

import (
	"fmt"
	"math"
	"sort"
	"strings"
)

// Hit is one control the capture layer found in a live window.
type Hit struct {
	Name string
	Rect [4]int // x, y, w, h in capture pixels
	Role string
}

// Finder is the capture layer's question: the controls in the window whose
// title matches, whose accessible name matches, and - on every call - every
// accessible name in that window. The full list is what makes a miss useful
// and what lets the replay say what appeared without a second question.
type Finder interface {
	FindByName(windowTitle, name string) (hits []Hit, names []string, err error)
}

// Step is the part of a take's step that resolution needs.
type Step struct {
	N       int
	Title   string
	Kind    string
	Name    string // the control's own name, as the take recorded it
	Click   [2]int // where the pointer was
	Control [4]int // the field's rectangle, for a typed step
}

// Status is what happened to one step.
type Status string

const (
	Found      Status = "found"             // one control, by name
	Ambiguous  Status = "ambiguous"         // several by name, the nearest taken
	WithData   Status = "matched-with-data" // matched on the first word; the rest is data
	ByPosition Status = "by-position"       // no name matched, the recorded rectangle used
	Missing    Status = "missing"           // nothing matched
	NoTarget   Status = "no-target"         // the take recorded nothing to look for
)

// Result is one step's answer.
type Result struct {
	Step   int
	Title  string
	Status Status
	Chosen *Hit
	Names  []string // every name in the window, so a miss is not a dead end
	Note   string
}

// Resolve walks the steps and asks the live window for each one's control. It
// stops asking at the first error from the finder and returns what it has.
func Resolve(f Finder, windowTitle string, steps []Step) ([]Result, error) {
	out := make([]Result, 0, len(steps))
	for _, s := range steps {
		r := Result{Step: s.N, Title: s.Title}
		if strings.TrimSpace(s.Name) == "" && s.Control == [4]int{} {
			r.Status = NoTarget
			r.Note = "the take recorded no control for this step"
			out = append(out, r)
			continue
		}
		hits, names, err := f.FindByName(windowTitle, s.Name)
		if err != nil {
			return out, fmt.Errorf("step %d: %w", s.N, err)
		}
		r.Names = names
		if strings.TrimSpace(s.Name) == "" {
			// Nothing to match on, but the take knows where the field was.
			r.Status = ByPosition
			r.Chosen = &Hit{Name: "", Rect: s.Control}
			r.Note = "no name was recorded, so this is where the field was, not where it is"
			out = append(out, r)
			continue
		}
		switch {
		case len(hits) == 1:
			r.Status = Found
			r.Chosen = &hits[0]
		case len(hits) > 1:
			// Several controls answer to the same name. The one nearest the
			// recorded point is the one the person clicked; saying so is the
			// difference between a guess and a report.
			best := nearest(hits, s.Click)
			r.Status = Ambiguous
			r.Chosen = &hits[best]
			r.Note = fmt.Sprintf("%d controls answer to %q; took the one at %d,%d, nearest the recorded point",
				len(hits), s.Name, hits[best].Rect[0], hits[best].Rect[1])
		default:
			// Nothing matched by name. A name that carries data will never
			// match exactly, so it gets one rule and one warning.
			if withData := byData(s.Name, names, hits); withData != nil {
				r.Status = WithData
				r.Chosen = withData
				r.Note = fmt.Sprintf("matched %q as data: the window has %q", s.Name, withData.Name)
				out = append(out, r)
				continue
			}
			if s.Control != [4]int{} {
				r.Status = ByPosition
				r.Chosen = &Hit{Name: s.Name, Rect: s.Control}
				r.Note = fmt.Sprintf("no control is called %q; this is where it was when the take was recorded", s.Name)
			} else {
				r.Status = Missing
				r.Note = fmt.Sprintf("no control is called %q", s.Name)
			}
		}
		out = append(out, r)
	}
	return out, nil
}

// byData looks for a control whose name differs from the recorded one only in
// its second token, and returns it with its rectangle when the finder gave us
// one.
func byData(recorded string, names []string, hits []Hit) *Hit {
	for _, n := range names {
		if !MatchName(recorded, n) {
			continue
		}
		for i := range hits {
			if hits[i].Name == n {
				return &hits[i]
			}
		}
		return &Hit{Name: n}
	}
	return nil
}

// MatchName is the one rule for a name that carries data: same first word of
// three characters or more, exactly two tokens in each name, and the second
// tokens differ. "Invoice INV-0042" matches "Invoice INV-0197"; "Invoice
// INV-0042 net 30" does not, and neither does "Invoice" against "Invoice
// INV-0042", because a control that gained a token is a different control.
func MatchName(recorded, live string) bool {
	r := strings.Fields(recorded)
	l := strings.Fields(live)
	if len(r) != 2 || len(l) != 2 {
		return false
	}
	if len(r[0]) < 3 || !strings.EqualFold(r[0], l[0]) {
		return false
	}
	return !strings.EqualFold(r[1], l[1])
}

// nearest returns the index of the hit closest to the point, measured from the
// control's centre. Ties keep the earlier hit, so the same window resolves the
// same way twice.
func nearest(hits []Hit, at [2]int) int {
	best, bestD := 0, math.Inf(1)
	for i, h := range hits {
		cx := float64(h.Rect[0]) + float64(h.Rect[2])/2
		cy := float64(h.Rect[1]) + float64(h.Rect[3])/2
		d := math.Hypot(cx-float64(at[0]), cy-float64(at[1]))
		if d < bestD {
			best, bestD = i, d
		}
	}
	return best
}

// Summary is the one line a person reads first: how many steps still find what
// they found, and how many do not.
type Summary struct {
	Total     int
	Resolved  int
	Ambiguous int
	WithData  int
	ByPos     int
	Missing   int
	NoTarget  int
}

func Summarise(results []Result) Summary {
	s := Summary{Total: len(results)}
	for _, r := range results {
		switch r.Status {
		case Found:
			s.Resolved++
		case Ambiguous:
			s.Resolved++
			s.Ambiguous++
		case WithData:
			s.Resolved++
			s.WithData++
		case ByPosition:
			s.ByPos++
		case Missing:
			s.Missing++
		case NoTarget:
			s.NoTarget++
		}
	}
	return s
}

// Line is the summary as a person reads it. A take where nothing could be
// looked for says so plainly instead of reading like a clean run.
func (s Summary) Line() string {
	if s.Total == 0 {
		return "no steps to replay"
	}
	if s.Resolved == 0 && s.ByPos == 0 {
		return fmt.Sprintf("%d steps, none of them resolved - this take cannot tell you when it goes stale", s.Total)
	}
	parts := []string{fmt.Sprintf("%d of %d resolved", s.Resolved, s.Total)}
	if s.Ambiguous > 0 {
		parts = append(parts, fmt.Sprintf("%d by nearest match", s.Ambiguous))
	}
	if s.WithData > 0 {
		parts = append(parts, fmt.Sprintf("%d matched on a name that carries data", s.WithData))
	}
	if s.ByPos > 0 {
		parts = append(parts, fmt.Sprintf("%d by position only", s.ByPos))
	}
	if s.Missing > 0 {
		parts = append(parts, fmt.Sprintf("%d missing", s.Missing))
	}
	if s.NoTarget > 0 {
		parts = append(parts, fmt.Sprintf("%d with no control recorded", s.NoTarget))
	}
	return strings.Join(parts, ", ")
}

// Report renders the run as the text a person reads: one line per step, the
// names the window has when one is missing, and the summary.
func Report(results []Result) string {
	var b strings.Builder
	for _, r := range results {
		mark := "ok"
		switch r.Status {
		case Found:
			mark = "ok, found by name"
		case Ambiguous:
			mark = "ok, " + r.Note
		case WithData:
			mark = "MATCHED WITH DATA - " + r.Note
		case ByPosition:
			mark = "BY POSITION - " + r.Note
		case Missing:
			mark = "TARGET MISSING - " + r.Note
		case NoTarget:
			mark = "NOT CHECKED - " + r.Note
		}
		fmt.Fprintf(&b, "step %d  %-28s %s\n", r.Step, clip(r.Title, 28), mark)
		if r.Status == Missing || r.Status == ByPosition {
			if len(r.Names) > 0 {
				names := append([]string(nil), r.Names...)
				sort.Strings(names)
				fmt.Fprintf(&b, "        the window has: %s\n", strings.Join(names, ", "))
			}
		}
	}
	b.WriteString("summary: " + Summarise(results).Line() + "\n")
	return b.String()
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	if n <= 1 {
		return s[:n]
	}
	return s[:n-1] + "…"
}
