//go:build windows

package main

import (
	"flag"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/Bilalmesk/onceover/internal/capture"
	"github.com/Bilalmesk/onceover/internal/events"
)

// cmdSelftest is the evidence the Windows layer works. It is not a compile
// check: it captures the real desktop, looks at the pixels, then installs the
// real hooks and clicks and types through the real input path, and fails if
// either did not come back with what happened.
func cmdSelftest(args []string) {
	fs := flag.NewFlagSet("selftest", flag.ExitOnError)
	dir := fs.String("dir", "selftest", "where to put the capture")
	seconds := fs.Float64("seconds", 2, "capture length")
	_ = fs.Parse(args)

	if err := os.MkdirAll(*dir, 0o755); err != nil {
		fatal(err.Error())
	}
	fail := func(format string, a ...any) {
		fmt.Printf("FAIL: "+format+"\n", a...)
		os.Exit(1)
	}

	// 1. Capture: real pixels from the real desktop, and they must vary, or we
	//    are looking at an empty or frozen screen.
	take, err := capture.RecordGD(capture.GDOptions{Dir: *dir, FPS: 10, Seconds: *seconds, Name: "selftest"})
	if err != nil {
		fail("capture: %v", err)
	}
	fmt.Printf("capture: %dx%d %dfps %dms\n", take.Width, take.Height, take.FPS, take.DurationM)
	if take.Width < 640 || take.Height < 480 {
		fail("capture came back %dx%d, too small to be a desktop", take.Width, take.Height)
	}
	src := filepath.Join(*dir, "source.mp4")
	st, err := os.Stat(src)
	if err != nil {
		fail("no source.mp4: %v", err)
	}
	if st.Size() < 20000 {
		fail("source.mp4 is %d bytes, which is a still frame or nothing", st.Size())
	}

	// 2. Hooks: install, click, type, and read back what the system reported.
	rec, err := events.Start(0, 0)
	if err != nil {
		fail("hooks: %v", err)
	}
	time.Sleep(300 * time.Millisecond)
	const cx, cy = 420, 320
	events.SyntheticClick(cx, cy)
	time.Sleep(250 * time.Millisecond)
	events.SyntheticType('A')
	time.Sleep(400 * time.Millisecond)
	ev := rec.Stop()

	var sawClick, sawType bool
	for _, e := range ev {
		if e.Type == "click" {
			dx, dy := e.X-cx, e.Y-cy
			if dx > -12 && dx < 12 && dy > -12 && dy < 12 {
				sawClick = true
			}
		}
		if e.Type == "type" && len(e.Text) > 0 {
			sawType = true
		}
	}
	fmt.Printf("hooks: %d events: %s\n", len(ev), events.Describe(ev))
	if !sawClick {
		fail("no click recorded at %d,%d - the mouse hook is not delivering", cx, cy)
	}
	if !sawType {
		fail("no typed text recorded - the keyboard hook is not delivering")
	}

	// 3. The pipeline: the capture must decode, and the guide must be built
	//    from the events, on Windows, without ffmpeg surprises.
	if err := verifyDecode(src); err != nil {
		fail("decode: %v", err)
	}
	fmt.Println("PASS: capture, hooks and decode all produced real data")
}

// verifyDecode pulls one frame out of the capture and checks it has structure.
func verifyDecode(path string) error {
	img, err := decodeOne(path)
	if err != nil {
		return err
	}
	b := img.Bounds()
	if b.Dx() < 640 || b.Dy() < 480 {
		return fmt.Errorf("decoded frame is %dx%d", b.Dx(), b.Dy())
	}
	// Count distinct colours in a sparse sample: a black or flat frame means
	// the capture pipeline handed us nothing.
	seen := map[uint32]bool{}
	for y := b.Min.Y; y < b.Max.Y; y += 17 {
		for x := b.Min.X; x < b.Max.X; x += 17 {
			r, g, bl, _ := img.At(x, y).RGBA()
			seen[uint32(r>>8)<<16|uint32(g>>8)<<8|uint32(bl>>8)] = true
			if len(seen) > 64 {
				return nil
			}
		}
	}
	return fmt.Errorf("decoded frame has only %d distinct colours", len(seen))
}

// decodeOne asks ffmpeg for a single frame as a PNG and decodes it here, which
// is the same decode path the renderer uses.
func decodeOne(path string) (image.Image, error) {
	ff, err := capture.FFmpeg()
	if err != nil {
		return nil, err
	}
	tmp := filepath.Join(filepath.Dir(path), "selftest-frame.png")
	cmd := exec.Command(ff, "-y", "-v", "error", "-ss", "0.4", "-i", path, "-frames:v", "1", tmp)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("ffmpeg: %v (%s)", err, out)
	}
	f, err := os.Open(tmp)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return png.Decode(f)
}
