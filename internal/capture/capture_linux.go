//go:build linux

// Package capture grabs the screen. On Windows the frames come from the
// desktop through ffmpeg's gdigrab input; here, for development on a headless
// box, they come from the Xvfb framebuffer file, which is a real capture of a
// real display, just a virtual one.
package capture

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/Bilalmesk/onceover/internal/model"
)

// FBOptions describe a framebuffer capture.
type FBOptions struct {
	Dir     string  // take directory
	FBDir   string  // directory holding Xvfb_screen0
	FPS     int     // frames per second
	Seconds float64 // capture length
	Name    string
}

type xwdHeader struct {
	width, height int
	bytesPerLine  int
	bpp           int
	offset        int
}

func readXWDHeader(f *os.File) (xwdHeader, error) {
	var h xwdHeader
	buf := make([]byte, 100)
	if _, err := f.ReadAt(buf, 0); err != nil {
		return h, err
	}
	fld := make([]uint32, 25)
	for i := 0; i < 25; i++ {
		fld[i] = binary.BigEndian.Uint32(buf[i*4:])
	}
	hdrSize := int(fld[0])
	ncolors := int(fld[19])
	h.width = int(fld[4])
	h.height = int(fld[5])
	h.bytesPerLine = int(fld[12])
	h.bpp = int(fld[11])
	h.offset = hdrSize + ncolors*12
	if h.width <= 0 || h.height <= 0 || h.bytesPerLine <= 0 || h.bpp != 32 {
		return h, fmt.Errorf("unexpected framebuffer format: %dx%d bpl=%d bpp=%d", h.width, h.height, h.bytesPerLine, h.bpp)
	}
	return h, nil
}

// RecordFB captures the framebuffer for the requested time and encodes it to
// source.mp4 in the take directory.
func RecordFB(o FBOptions) (*model.Take, error) {
	if o.FPS == 0 {
		o.FPS = 24
	}
	fbPath := filepath.Join(o.FBDir, "Xvfb_screen0")
	f, err := os.Open(fbPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	hdr, err := readXWDHeader(f)
	if err != nil {
		return nil, err
	}

	take := &model.Take{
		Name: o.Name, Width: hdr.width, Height: hdr.height, FPS: o.FPS,
		Start: model.Now(), OS: "linux", Source: "xvfb-framebuffer",
	}
	if err := writeTake(o.Dir, take); err != nil {
		return nil, err
	}

	rawPath := filepath.Join(o.Dir, "frames.raw")
	raw, err := os.Create(rawPath)
	if err != nil {
		return nil, err
	}
	defer os.Remove(rawPath)

	row := make([]byte, hdr.bytesPerLine)
	frame := make([]byte, hdr.width*hdr.height*4)
	start := time.Now()
	dur := time.Duration(o.Seconds * float64(time.Second))
	frames := 0
	for {
		elapsed := time.Since(start)
		if elapsed > dur {
			break
		}
		want := int(elapsed.Seconds()*float64(o.FPS)) + 1
		for frames < want {
			// One grab, written once per slot we are behind, so the stream
			// keeps a constant frame rate even when a grab is slow.
			for y := 0; y < hdr.height; y++ {
				if _, err := f.ReadAt(row, int64(hdr.offset+y*hdr.bytesPerLine)); err != nil {
					return nil, fmt.Errorf("read framebuffer row %d: %w", y, err)
				}
				copy(frame[y*hdr.width*4:(y+1)*hdr.width*4], row[:hdr.width*4])
			}
			if _, err := raw.Write(frame); err != nil {
				return nil, err
			}
			frames++
		}
		// Aim for the next slot; a 1 ms nap keeps the loop honest.
		next := start.Add(time.Duration(float64(frames) / float64(o.FPS) * float64(time.Second)))
		if d := time.Until(next); d > time.Millisecond {
			time.Sleep(d - time.Millisecond)
		} else {
			time.Sleep(time.Millisecond)
		}
	}
	if err := raw.Close(); err != nil {
		return nil, err
	}
	if frames == 0 {
		return nil, errors.New("captured no frames")
	}

	out := filepath.Join(o.Dir, "source.mp4")
	cmd := exec.Command("ffmpeg", "-y", "-v", "error",
		"-f", "rawvideo", "-pix_fmt", "bgra",
		"-s", fmt.Sprintf("%dx%d", hdr.width, hdr.height),
		"-r", fmt.Sprint(o.FPS), "-i", rawPath,
		"-an", "-c:v", "libx264", "-preset", "ultrafast", "-crf", "14",
		"-pix_fmt", "yuv420p", out)
	cmd.Stdout = io.Discard
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("encode source: %w", err)
	}

	take.DurationM = int64(float64(frames) / float64(o.FPS) * 1000)
	if err := writeTake(o.Dir, take); err != nil {
		return nil, err
	}
	return take, nil
}

func writeTake(dir string, t *model.Take) error {
	b, err := jsonMarshal(t)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "take.json"), b, 0o644)
}
