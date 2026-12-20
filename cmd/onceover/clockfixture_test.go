package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Bilalmesk/onceover/internal/camera"
	"github.com/Bilalmesk/onceover/internal/guide"
	"github.com/Bilalmesk/onceover/internal/model"
	"github.com/Bilalmesk/onceover/internal/project"
	"github.com/Bilalmesk/onceover/internal/timeline"
)

// The fixture's offset has to be nonzero, or the direction of the correction
// lives only in a unit test that asserts the same arithmetic it is testing: a
// still take whose offset is zero agrees with whatever the code does, which is
// how a wrong sign survived a night of proofs.
//
// So this builds a video whose picture changes at 2.000 s, stamps the click
// 400 ms later than that, and runs the real path - guide.Derive with the
// offset the clock would have measured - to ask where the step's moment lands.
// It lands on the change with the offset subtracted, and 800 ms past it with
// the offset added.
func TestAStepLandsOnTheActionWhenTheOffsetIsNotZero(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg to make the fixture with")
	}
	dir := t.TempDir()
	clip := filepath.Join(dir, "source.mp4")
	// Still, then a white box appears at 2.000 s and stays.
	gen := exec.Command("ffmpeg", "-y", "-v", "error",
		"-f", "lavfi", "-i", "color=c=black:s=320x180:r=24:d=3",
		"-vf", "drawbox=enable='gte(t,2)':x=40:y=40:w=120:h=100:color=white:t=fill",
		"-pix_fmt", "yuv420p", clip)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("making the fixture: %v: %s", err, out)
	}
	changeMs := changeIn(clip, t)
	if changeMs < 1900 || changeMs > 2100 {
		t.Fatalf("the fixture's own change is at %.0f ms, not the 2000 ms it was made with", changeMs)
	}

	const (
		eventMs = int64(2400) // stamped 400 ms after the picture changes
		offMs   = int64(400)  // what internal/clock measures: event time minus video time
		openMs  = 480         // stepcut's lead before the first action
	)
	base := int64(1797800000000)
	take := model.Take{Name: "clock", Width: 320, Height: 180, FPS: 24, DurationM: 3000,
		Start: base, OS: "linux", Source: "fixture"}
	b, _ := json.Marshal(take)
	if err := os.WriteFile(filepath.Join(dir, "take.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	ev := model.Event{T: base + eventMs, Type: "click", X: 100, Y: 90, Button: 1}
	eb, _ := json.Marshal(ev)
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), append(eb, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := project.Open(dir)
	if err != nil {
		t.Fatalf("opening the fixture: %v", err)
	}
	if firstTaskMs(p) != float64(eventMs) {
		t.Fatalf("the fixture's first action reads as %.0f ms, not %d", firstTaskMs(p), eventMs)
	}

	for _, c := range []struct {
		name  string
		clock int64
		want  bool
	}{
		{"subtracted, as the clock measures it", offMs, true},
		{"added, which is the other direction", -offMs, false},
	} {
		cam := camera.Build(p.Events, p.Take.Width, p.Take.Height, p.DurationMs(), camera.Options{})
		tl := timeline.Build(p.Activity(), p.DurationMs(),
			timeline.Options{From: firstTaskMs(p) - float64(openMs) - float64(offMs)})
		steps, err := guide.Derive(p, cam, tl, guide.Options{OCR: false, ClockMs: c.clock})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if len(steps) == 0 {
			t.Fatalf("%s: no steps derived", c.name)
		}
		got := tl.Src(steps[0].Out)
		d := got - changeMs
		limit := 2 * 1000.0 / 24
		if c.want && (d > limit || d < -limit) {
			t.Fatalf("%s: the step's moment shows source %.0f ms, the picture changes at %.0f ms (off %.0f)", c.name, got, changeMs, d)
		}
		if !c.want && d <= limit && d >= -limit {
			t.Fatalf("%s: it landed on the change too (%.0f vs %.0f), so this fixture does not tell the directions apart", c.name, got, changeMs)
		}
		if c.want {
			fmt.Printf("    the step lands at source %.0f ms, the picture changes at %.0f ms\n", got, changeMs)
		}
	}
}

// changeIn is the source millisecond where the fixture's picture changes,
// measured from the video rather than from the test's own belief about it.
func changeIn(clip string, t *testing.T) float64 {
	t.Helper()
	cmd := exec.Command("ffmpeg", "-v", "error", "-i", clip,
		"-vf", "scale=32:18,format=gray", "-f", "rawvideo", "-")
	out, err := cmd.Output()
	if err != nil || len(out) == 0 {
		t.Fatalf("reading the fixture back: %v", err)
	}
	const n = 32 * 18
	frames := len(out) / n
	best, bestAt := 0.0, -1
	for i := 1; i < frames; i++ {
		a, b := out[(i-1)*n:i*n], out[i*n:(i+1)*n]
		var sum float64
		for j := range a {
			d := int(a[j]) - int(b[j])
			if d < 0 {
				d = -d
			}
			sum += float64(d)
		}
		if mean := sum / n; mean > best {
			best, bestAt = mean, i
		}
	}
	if bestAt < 0 {
		t.Fatal("the fixture never changes")
	}
	return float64(bestAt) * 1000 / 24
}
