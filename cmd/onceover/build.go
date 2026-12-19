package main

import (
	"fmt"

	"github.com/Bilalmesk/onceover/internal/camera"
	"github.com/Bilalmesk/onceover/internal/demo"
	"github.com/Bilalmesk/onceover/internal/guide"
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
}

// buildTake runs the whole pipeline for one take directory: the clip, the
// guide and the walkthrough from the same capture. The window calls this, and
// so does the command line, so there is only one way a take is built.
func buildTake(dir string, o buildOptions) (int, error) {
	p, err := project.Open(dir)
	if err != nil {
		return 0, err
	}
	if !o.Quiet {
		fmt.Printf("take: %dx%d %dfps %.1fs, %d events\n", p.Take.Width, p.Take.Height,
			p.Take.FPS, p.DurationMs()/1000, len(p.Events))
	}

	tl := timeline.Build(p.Activity(), p.DurationMs(), timeline.Options{})
	cam := camera.Build(p.Events, p.Take.Width, p.Take.Height, p.DurationMs(), camera.Options{})
	if !o.Quiet {
		fmt.Printf("timeline: %.1fs -> %.1fs (cut %.1fs)\n", tl.Duration/1000, tl.Total/1000, tl.Cut/1000)
	}

	if o.Only == "" || o.Only == "clip" {
		ro := render.Options{Out: p.Out("clip.mp4"), Fast: o.Fast}
		if p.Take.Width >= 1900 {
			ro.W, ro.H = 1920, 1080
		}
		st, err := render.Clip(p, cam, tl, redact.Spans(p.Events), ro)
		if err != nil {
			return 0, fmt.Errorf("clip: %w", err)
		}
		if !o.Quiet {
			fmt.Printf("clip: %d frames, %.1fs\n", st.Frames, st.Seconds)
		}
	}

	var steps []guide.Step
	if o.Only == "" || o.Only == "guide" || o.Only == "demo" {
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
		if err := demo.HTML(p, steps, guide.Options{Title: o.Title}, p.Out("demo.html")); err != nil {
			return 0, fmt.Errorf("demo html: %w", err)
		}
	}
	return len(steps), nil
}
