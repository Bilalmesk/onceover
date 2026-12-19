// Command onceover records the screen and turns one capture into a clip, a
// written guide and a clickable walkthrough.
package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/Bilalmesk/onceover/internal/camera"
	"github.com/Bilalmesk/onceover/internal/demo"
	"github.com/Bilalmesk/onceover/internal/guide"
	"github.com/Bilalmesk/onceover/internal/project"
	"github.com/Bilalmesk/onceover/internal/redact"
	"github.com/Bilalmesk/onceover/internal/render"
	"github.com/Bilalmesk/onceover/internal/timeline"
)

const version = "0.1.0"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "record":
		cmdRecord(os.Args[2:])
	case "build":
		cmdBuild(os.Args[2:])
	case "ui":
		cmdUI(os.Args[2:])
	case "serve":
		cmdServe(os.Args[2:])
	case "selftest":
		cmdSelftest(os.Args[2:])
	case "version":
		fmt.Println("onceover", version)
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `onceover - record once, get the clip, the guide and the walkthrough

  onceover record --dir DIR --fbdir DIR [--fps 24] [--seconds 40]
  onceover build  --dir DIR [--fast] [--no-ocr] [--rtl] [--title TEXT] [--app NAME]
`)
}

func cmdRecord(args []string) {
	fs := flag.NewFlagSet("record", flag.ExitOnError)
	dir := fs.String("dir", "", "take directory")
	fbdir := fs.String("fbdir", "", "framebuffer directory (development capture)")
	fps := fs.Int("fps", 24, "frames per second")
	seconds := fs.Float64("seconds", 40, "capture length")
	name := fs.String("name", "", "take name")
	_ = fs.Parse(args)
	if *dir == "" {
		fatal("record: --dir is required")
	}
	if err := os.MkdirAll(*dir, 0o755); err != nil {
		fatal(err.Error())
	}
	take, err := recordTake(*dir, *fbdir, *fps, *seconds, *name)
	if err != nil {
		fatal(err.Error())
	}
	fmt.Printf("captured %dx%d %dfps %.1fs -> %s\n", take.Width, take.Height, take.FPS,
		float64(take.DurationM)/1000, *dir)
}

func cmdBuild(args []string) {
	fs := flag.NewFlagSet("build", flag.ExitOnError)
	dir := fs.String("dir", "", "take directory")
	fast := fs.Bool("fast", false, "cheap resampling (draft)")
	noOCR := fs.Bool("no-ocr", false, "skip reading labels off the screen")
	rtl := fs.Bool("rtl", false, "right-to-left guide")
	title := fs.String("title", "", "guide title")
	app := fs.String("app", "", "app name on the guide")
	only := fs.String("only", "", "run one stage: clip, guide, demo")
	_ = fs.Parse(args)
	if *dir == "" {
		fatal("build: --dir is required")
	}
	start := time.Now()
	p, err := project.Open(*dir)
	if err != nil {
		fatal(err.Error())
	}
	fmt.Printf("take: %dx%d %dfps %.1fs, %d events\n", p.Take.Width, p.Take.Height, p.Take.FPS,
		p.DurationMs()/1000, len(p.Events))

	tl := timeline.Build(p.Activity(), p.DurationMs(), timeline.Options{})
	cam := camera.Build(p.Events, p.Take.Width, p.Take.Height, p.DurationMs(), camera.Options{})
	fmt.Printf("timeline: %.1fs -> %.1fs (cut %.1fs)\n", tl.Duration/1000, tl.Total/1000, tl.Cut/1000)

	if *only == "" || *only == "clip" {
		ro := render.Options{Out: p.Out("clip.mp4"), Fast: *fast}
		if p.Take.Width >= 1900 {
			// Match a 1080p capture so a zoomed frame is a crop, not an upscale.
			ro.W, ro.H = 1920, 1080
		}
		st, err := render.Clip(p, cam, tl, redact.Spans(p.Events), ro)
		if err != nil {
			fatal("clip: " + err.Error())
		}
		fmt.Printf("clip: %d frames, %.1fs -> %s\n", st.Frames, st.Seconds, p.Out("clip.mp4"))
	}

	var steps []guide.Step
	if *only == "" || *only == "guide" || *only == "demo" {
		steps, err = guide.Derive(p, cam, tl, guide.Options{
			OCR: !*noOCR, RTL: *rtl, Title: *title, AppName: *app,
		})
		if err != nil {
			fatal("guide: " + err.Error())
		}
		fmt.Printf("guide: %d steps\n", len(steps))
		for _, s := range steps {
			fmt.Printf("  %d. %s  (t=%.1fs -> clip %.1fs)\n", s.N, s.Title, float64(s.T)/1000, s.Out/1000)
		}
	}
	if err := guide.SaveSteps(p, steps); err != nil {
		fatal("steps: " + err.Error())
	}
	if *only == "" || *only == "guide" {
		if err := guide.HTML(p, steps, guide.Options{RTL: *rtl, Title: *title, AppName: *app}, p.Out("guide.html")); err != nil {
			fatal("guide html: " + err.Error())
		}
		fmt.Println("guide: " + p.Out("guide.html"))
	}
	if *only == "" || *only == "demo" {
		if err := demo.HTML(p, steps, guide.Options{Title: *title}, p.Out("demo.html")); err != nil {
			fatal("demo html: " + err.Error())
		}
		fmt.Println("walkthrough: " + p.Out("demo.html"))
	}
	fmt.Printf("done in %.1fs\n", time.Since(start).Seconds())
}

func fatal(msg string) {
	fmt.Fprintln(os.Stderr, "onceover: "+msg)
	os.Exit(1)
}
