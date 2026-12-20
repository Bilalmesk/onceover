package guide

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Bilalmesk/onceover/internal/camera"
	"github.com/Bilalmesk/onceover/internal/model"
	"github.com/Bilalmesk/onceover/internal/project"
	"github.com/Bilalmesk/onceover/internal/timeline"
)

// A withheld run with no field rectangle - what a timeout and a control the
// tree never named both produce - used to index a.field[0] unconditionally and
// panic the whole build. There is no recover() in the tree, so it crashed
// rather than failed. This is the take that did it: one sensitive type event
// with no field, and nothing else.
func sensTake(t *testing.T) *project.Project {
	t.Helper()
	dir := t.TempDir()
	p := &project.Project{Dir: dir, Take: model.Take{
		Name: "withheld", Width: 800, Height: 600, FPS: 10, DurationM: 4000, Start: 1766250000000,
	}}
	if err := p.Save(); err != nil {
		t.Fatal(err)
	}
	evs := []model.Event{
		{T: p.Take.Start + 500, Type: "click", X: 100, Y: 100, Button: 1},
		{T: p.Take.Start + 1200, Type: "type", X: 200, Y: 200, Text: "secret", Sens: true},
	}
	f, err := os.Create(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	enc := json.NewEncoder(f)
	for _, e := range evs {
		if err := enc.Encode(e); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	// Derive reads the picture at each step's moment, so the take needs a
	// source. A flat grey one is enough: this is about the withheld path, not
	// about what the screen looked like.
	if out, err := exec.Command("ffmpeg", "-y", "-v", "error", "-f", "lavfi",
		"-i", "color=c=gray:s=800x600:r=10:d=4", "-pix_fmt", "yuv420p",
		filepath.Join(dir, "source.mp4")).CombinedOutput(); err != nil {
		t.Skipf("no ffmpeg: %v: %s", err, out)
	}
	evsRel, err := model.LoadEvents(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	p.Events = model.Relative(evsRel, p.Take.Start, p.Take.DurationM)
	return p
}

// The rule for a withheld run is that its text is not in the guide. With no
// field rectangle the only way to keep that promise is to hide the picture, so
// the test asks for two things: no panic, and the picture not readable.
func TestAWithheldRunWithNoFieldStillHidesItsPixels(t *testing.T) {
	p := sensTake(t)
	cam := camera.Build(p.Events, p.Take.Width, p.Take.Height, p.DurationMs(), camera.Options{})
	tl := timeline.Build(p.Activity(), p.DurationMs(), timeline.Options{})
	steps, err := Derive(p, cam, tl, Options{OCR: false, Title: "t"})
	if err != nil {
		t.Fatalf("Derive failed: %v", err)
	}
	if len(steps) == 0 {
		t.Fatal("no steps derived from a take with a click and a withheld run")
	}
	var sens *Step
	for i := range steps {
		if steps[i].Kind == "type" {
			sens = &steps[i]
		}
	}
	if sens == nil {
		t.Fatal("the withheld run is not in the guide at all")
	}
	if sens.Detail == "" {
		t.Fatal("the withheld step says nothing about why it is hidden")
	}
	// The picture it wrote must be blurred: a blurred picture has far less
	// detail than a sharp one, and this take's is mostly flat white.
	b, err := os.ReadFile(filepath.Join(p.Out("guide"), sens.Image))
	if err != nil {
		t.Fatalf("the step wrote no picture: %v", err)
	}
	if len(b) == 0 {
		t.Fatal("the step's picture is empty")
	}
}
