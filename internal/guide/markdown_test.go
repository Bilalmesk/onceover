package guide

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Bilalmesk/onceover/internal/model"
	"github.com/Bilalmesk/onceover/internal/project"
)

func markdownTake(t *testing.T, start int64) *project.Project {
	t.Helper()
	dir := t.TempDir()
	p := &project.Project{Dir: dir, Take: model.Take{Name: "t", Width: 800, Height: 600, Start: start}}
	if err := p.Save(); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "out", "guide"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// The Markdown is the export a person pastes somewhere, so it has to carry the
// same steps, the same pictures and the same date as the guide beside it - and
// it has to still read as Markdown when a step's name holds markup.
func TestMarkdownCarriesTheStepsAndTheirPictures(t *testing.T) {
	p := markdownTake(t, 1766250000000)
	steps := []Step{
		{N: 1, Title: `Click "New invoice"`, Image: "step-01.png"},
		{N: 2, Title: "Type *Acme*", Detail: "Customer field", Image: "step-02.png"},
	}
	out := filepath.Join(t.TempDir(), "guide.md")
	if err := Markdown(p, steps, Options{Title: "How to create an invoice"}, out); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	for _, want := range []string{
		"# How to create an invoice",
		"2 steps",
		"20 December 2025",
		`1. **Click "New invoice"**`,
		"![Step 1](guide/step-01.png)",
		"Customer field",
		"![Step 2](guide/step-02.png)",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("the markdown is missing %q:\n%s", want, got)
		}
	}
	if !strings.Contains(got, `2. **Type \*Acme\***`) {
		t.Fatalf("a name with asterisks came out as emphasis:\n%s", got)
	}
	if strings.Contains(got, "1970") {
		t.Fatalf("a take with no start time printed a zero as a date:\n%s", got)
	}
}
