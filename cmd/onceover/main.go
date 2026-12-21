// Command onceover records the screen and turns one capture into a clip, a
// written guide and a clickable walkthrough.
package main

import (
	"flag"
	"fmt"
	"os"
	"time"
)

// version is the one place the app's version is written. It is a variable, not
// a constant, so -X can stamp it: a linker flag on a constant is silently
// ignored, which is how this app shipped a build that could not say which
// build it was. The release tag is read from this same value.
var version = "0.1.10"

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
	case "replay":
		cmdReplay(os.Args[2:])
	case "serve":
		cmdServe(os.Args[2:])
	case "selftest":
		cmdSelftest(os.Args[2:])
	case "probe":
		cmdProbe(os.Args[2:])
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
	n, err := buildTake(*dir, buildOptions{
		Title: *title, App: *app, RTL: *rtl, NoOCR: *noOCR, Fast: *fast, Only: *only,
	})
	if err != nil {
		fatal(err.Error())
	}
	fmt.Printf("guide: %d steps\n", n)
	fmt.Printf("done in %.1fs\n", time.Since(start).Seconds())
}

func fatal(msg string) {
	fmt.Fprintln(os.Stderr, "onceover: "+msg)
	os.Exit(1)
}
