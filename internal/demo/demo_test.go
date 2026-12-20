package demo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Bilalmesk/onceover/internal/guide"
	"github.com/Bilalmesk/onceover/internal/model"
	"github.com/Bilalmesk/onceover/internal/project"
)

// A walkthrough is meant to be one file a person can send. It used to arrive
// with its pictures inside and its clip left behind as a sibling, so the page
// opened and the playback did not. This is the check that it arrives whole.
func TestWalkthroughIsOneFile(t *testing.T) {
	dir := t.TempDir()
	p := &project.Project{Dir: dir, Take: model.Take{Name: "t", Width: 800, Height: 600, Start: 1766250000000}}
	if err := os.MkdirAll(filepath.Join(dir, "out", "guide"), 0o755); err != nil {
		t.Fatal(err)
	}
	// A one-pixel PNG and a few bytes of "video": this test is about what ends
	// up inside the page, not about what the picture looks like.
	png := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0x0d, 'I', 'H', 'D', 'R'}
	if err := os.WriteFile(filepath.Join(dir, "out", "guide", "step-01.png"), png, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "out", "clip.mp4"), []byte("not really a video"), 0o644); err != nil {
		t.Fatal(err)
	}
	steps := []guide.Step{{N: 1, Title: "Click Save", Image: "step-01.png", Hot: [4]float64{10, 10, 40, 20}}}
	out := filepath.Join(dir, "out", "demo.html")
	if err := HTML(p, steps, guide.Options{Title: "Walkthrough"}, out); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	page := string(b)
	if !strings.Contains(page, "data:video/mp4;base64,") {
		t.Fatal("the walkthrough does not carry the clip inside it")
	}
	if !strings.Contains(page, "data:image/png;base64,") {
		t.Fatal("the walkthrough does not carry its pictures inside it")
	}
	if strings.Contains(page, `"clip.mp4"`) {
		t.Fatal("the walkthrough still points at a clip.mp4 beside it, so sending the file loses the playback")
	}
	if strings.Contains(page, "http://") || strings.Contains(page, "https://") {
		t.Fatal("the walkthrough asks for something off the machine")
	}
}
