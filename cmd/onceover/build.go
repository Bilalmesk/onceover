package main

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Bilalmesk/onceover/internal/camera"
	"github.com/Bilalmesk/onceover/internal/demo"
	"github.com/Bilalmesk/onceover/internal/guide"
	"github.com/Bilalmesk/onceover/internal/logline"
	"github.com/Bilalmesk/onceover/internal/project"
	"github.com/Bilalmesk/onceover/internal/redact"
	"github.com/Bilalmesk/onceover/internal/render"
	"github.com/Bilalmesk/onceover/internal/timeline"
)

// buildOptions are the choices a build takes.
type buildOptions struct {
	Title string
	App   string
	RTL   bool
	NoOCR bool
	Fast  bool
	Only  string // "", "clip", "guide", "demo"
	Quiet bool
	// Progress reports the stage and, for the clip, how many frames are done.
	// A build that cannot say where it is looks exactly like one that died.
	Progress func(stage string, done, total int)
	// Ctx stops the build when it is cancelled, so a build that has been
	// reported as timed out does not keep working behind the next one.
	Ctx context.Context
}

func (o *buildOptions) report(stage string, done, total int) {
	if o.Progress != nil {
		o.Progress(stage, done, total)
	}
	if !o.Quiet {
		if total > 0 {
			fmt.Printf("%s: %d of %d\n", stage, done, total)
		} else {
			fmt.Println(stage)
		}
	}
}

// buildTake runs the whole pipeline for one take directory: the clip, the
// guide and the walkthrough from the same capture. The window calls this, and
// so does the command line, so there is only one way a take is built.
func buildTake(dir string, o buildOptions) (int, error) {
	p, err := project.Open(dir)
	if err != nil {
		return 0, err
	}
	// A build starts only over a take whose events are on disk and not empty.
	// This is the cheap, deterministic check for the failure that cost a Windows
	// run: a take whose events were never written. Everything below reads them,
	// and a stage that fails deep inside is a worse way to find out.
	if len(p.Events) == 0 && o.Only != "clip" {
		return 0, fmt.Errorf("the take has nothing to build a guide from: %s", whyNoEvents(dir, p.Take.Start))
	}

	if !o.Quiet {
		fmt.Printf("take: %dx%d %dfps %.1fs, %d events\n", p.Take.Width, p.Take.Height,
			p.Take.FPS, p.DurationMs()/1000, len(p.Events))
		// When the take happened, and when this build is running, side by side.
		// A guide carries the take's own date, and printing both is how a date
		// that is a year out says which of the two is wrong.
		recorded := "no start time"
		if p.Take.Start > 0 {
			recorded = time.Unix(0, p.Take.Start*int64(time.Millisecond)).Local().Format("2 January 2006 15:04")
		}
		fmt.Printf("take: recorded %s (%d ms), building now %s\n",
			recorded, p.Take.Start, time.Now().Format("2 January 2006 15:04"))
	}

	// The capture has to be the size the take says it is. When a cut does not
	// reach the video, the frames are decoded at one size and drawn as another,
	// and the clip is a sheared or shrunken picture of the wrong thing. This is
	// the check that says so before a person opens the file.
	if err := verifySourceSize(p); err != nil {
		return 0, err
	}
	o.report("reading the capture", 0, 0)
	// A clip begins with the task. The capture begins when the encoder starts,
	// and whatever is on screen then - a terminal, a desktop, our own window on
	// its way out - is not part of what the guide teaches.
	from := firstTaskMs(p) - 250
	if from < 0 {
		from = 0
	}
	tl := timeline.Build(p.Activity(), p.DurationMs(), timeline.Options{From: from})
	if !o.Quiet && from > 0 {
		fmt.Printf("clip: begins at %.1fs, the first click\n", from/1000)
	}
	cam := camera.Build(p.Events, p.Take.Width, p.Take.Height, p.DurationMs(), camera.Options{})
	if !o.Quiet {
		fmt.Printf("timeline: %.1fs -> %.1fs (cut %.1fs)\n", tl.Duration/1000, tl.Total/1000, tl.Cut/1000)
	}

	if o.Only == "" || o.Only == "clip" {
		o.report("rendering the clip", 0, 0)
		ro := render.Options{Out: p.Out("clip.mp4"), Fast: o.Fast, Ctx: o.Ctx,
			OnFrame: func(done, total int) { o.report("rendering the clip", done, total) },
			OnStage: func(stage string) { o.report(stage, 0, 0) }}
		// The output follows the window's shape. A 16:9 canvas around a window
		// that is not 16:9 is bars on both sides: the card is there to make the
		// capture look like a piece of work rather than a screen recording, not
		// to waste a quarter of the frame. A big window still gets 1080p.
		ro.W, ro.H = clipSize(p.Take.Width, p.Take.Height)
		cx, cy, cw, ch := render.CardGeometry(p.Take.Width, p.Take.Height, ro.W, ro.H, 30)
		// Printed whether the build is quiet or not. The run reads this line to
		// check the clip against the take, and a fact a check depends on cannot
		// be silent: quiet is for the window's own progress, not for the
		// numbers the proof is made of.
		fmt.Println(logline.Card(p.Take.Width, p.Take.Height, cw, ch, cx, cy, ro.W, ro.H))
		st, err := render.Clip(p, cam, tl, redact.Spans(p.Events), ro)
		if err != nil {
			return 0, fmt.Errorf("clip: %w", err)
		}
		if !o.Quiet {
			fmt.Printf("clip: %d frames, %.1fs\n", st.Frames, st.Seconds)
		}
	}

	// A guide is named after what it teaches. If the caller did not name it, the
	// name comes from the window that was being used, which is what a person
	// would say: "How to use Notepad", not "How to take-20261220-083455".
	if o.Title == "" {
		o.Title = titleFromEvents(p)
	}

	// A guide's step titles come from reading the control's name off the screen.
	// Without the reader, every click is labelled "Click here", which is not a
	// guide - so say which it will be, in the log, rather than let it look fine.
	if !o.NoOCR {
		if _, err := exec.LookPath("tesseract"); err != nil {
			o.report("no tesseract on this machine: steps will be labelled generically", 0, 0)
		}
	}

	var steps []guide.Step
	if o.Only == "" || o.Only == "guide" || o.Only == "demo" {
		o.report("writing the guide", 0, 0)
		steps, err = guide.Derive(p, cam, tl, guide.Options{
			OCR: !o.NoOCR, RTL: o.RTL, Title: o.Title, AppName: o.App,
		})
		if err != nil {
			return 0, fmt.Errorf("guide: %w", err)
		}
		if err := guide.SaveSteps(p, steps); err != nil {
			return 0, fmt.Errorf("steps: %w", err)
		}
	}
	if o.Only == "" || o.Only == "guide" {
		if err := guide.HTML(p, steps, guide.Options{RTL: o.RTL, Title: o.Title, AppName: o.App}, p.Out("guide.html")); err != nil {
			return 0, fmt.Errorf("guide html: %w", err)
		}
	}
	if o.Only == "" || o.Only == "demo" {
		o.report("writing the walkthrough", 0, 0)
		if err := demo.HTML(p, steps, guide.Options{Title: o.Title}, p.Out("demo.html")); err != nil {
			return 0, fmt.Errorf("demo html: %w", err)
		}
	}
	o.report("finished", 0, 0)
	return len(steps), nil
}

// clipSize is the finished clip's size: the capture at its own pixels with a
// margin around it. Upscaling a capture adds nothing but softness, so the card
// is 1:1 unless the window is bigger than a 1080p frame, in which case it is
// scaled down to fit one.
func clipSize(vw, vh int) (int, int) {
	const pad, maxW, maxH = 30, 1920, 1080
	if vw <= 0 || vh <= 0 {
		return 1600, 900
	}
	cw, ch := vw, vh
	if cw > maxW || ch > maxH {
		s := math.Min(float64(maxW)/float64(vw), float64(maxH)/float64(vh))
		cw = int(math.Round(float64(vw) * s))
		ch = int(math.Round(float64(vh) * s))
	}
	cw &^= 1
	ch &^= 1
	return cw + 2*pad, ch + 2*pad
}

// verifySourceSize decodes one frame of the capture and compares its size with
// the take's own numbers.
func verifySourceSize(p *project.Project) error {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil // no decoder here; that is a different failure
	}
	out, err := exec.Command(ff, "-v", "error", "-i", p.Source(), "-frames:v", "1",
		"-f", "rawvideo", "-pix_fmt", "rgb24", "-").Output()
	if err != nil {
		return fmt.Errorf("reading the capture %s: %w", p.Source(), err)
	}
	want := p.Take.Width * p.Take.Height * 3
	if len(out) != want {
		return fmt.Errorf("the capture is not the size the take says: one frame is %d bytes, "+
			"and %dx%d would be %d - the cut did not reach the video", len(out), p.Take.Width, p.Take.Height, want)
	}
	return nil
}

// firstTaskMs is when the person first did something, in source milliseconds:
// the first click, or failing that the first thing that happened at all.
func firstTaskMs(p *project.Project) float64 {
	first := -1.0
	for _, e := range p.Events {
		if e.Type == "click" && !e.Drop {
			if first < 0 || float64(e.T) < first {
				first = float64(e.T)
			}
		}
	}
	if first >= 0 {
		return first
	}
	for _, e := range p.Events {
		if e.Type == "type" || e.Type == "key" {
			if first < 0 || float64(e.T) < first {
				first = float64(e.T)
			}
		}
	}
	if first < 0 {
		return 0
	}
	return first
}

// whyNoEvents says which of the two reasons a take has no usable events, so the
// message does not blame the wrong one: nothing was written, or what was
// written falls outside the take's own time window.
func whyNoEvents(dir string, start int64) string {
	f, err := os.Open(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		return "no events.jsonl in " + dir
	}
	defer f.Close()
	raw := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 1<<22)
	for sc.Scan() {
		if len(bytes.TrimSpace(sc.Bytes())) > 0 {
			raw++
		}
	}
	if raw == 0 {
		return "events.jsonl is empty"
	}
	return fmt.Sprintf("%d events on disk, none inside the take's window (start %d ms)", raw, start)
}

// titleFromEvents names a take after the application it was recorded in: the
// window title that appears most often in the capture, with the document part
// trimmed off. It is a fallback, not a guess: with no window titles at all it
// says nothing rather than inventing a name.
func titleFromEvents(p *project.Project) string {
	counts := map[string]int{}
	for _, e := range p.Events {
		t := strings.TrimSpace(e.Title)
		if t == "" {
			continue
		}
		// "Untitled - Notepad" and "invoice.txt - Notepad" are both Notepad.
		if i := strings.LastIndex(t, " - "); i >= 0 {
			t = strings.TrimSpace(t[i+3:])
		}
		counts[t]++
	}
	best, n := "", 0
	for t, c := range counts {
		if c > n || (c == n && t < best) {
			best, n = t, c
		}
	}
	if best == "" {
		return ""
	}
	return "How to use " + best
}
