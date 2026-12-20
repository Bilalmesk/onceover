package stepcut

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// GIF writes a short looping picture of one step from the finished clip: a
// couple of seconds around a moment where the frame is held, so the loop shows
// a step happening rather than a camera drifting. It is the thing a person
// puts at the top of a README or a ticket, where a video will not play.
//
// It returns the path it wrote, or an error. A caller that cannot make one
// should carry on without it: the clip and the guide are the product, this is
// the picture of it.
type GifOptions struct {
	From   float64 // seconds into the clip
	Length float64 // seconds to keep
	Width  int     // output width in pixels
	FPS    int
}

func Gif(clipPath, outPath string, o GifOptions) error {
	if o.Length <= 0 {
		o.Length = 2
	}
	if o.Width <= 0 {
		o.Width = 720
	}
	if o.FPS <= 0 {
		o.FPS = 12
	}
	if o.From < 0 {
		o.From = 0
	}
	// One pass with a palette built from the same frames. A GIF made without
	// its own palette is the same picture with the colours guessed, and a
	// screenshot of a window is mostly flat panels, where that shows.
	filter := fmt.Sprintf(
		"fps=%d,scale=%d:-1:flags=lanczos,split[a][b];[a]palettegen=max_colors=128:stats_mode=diff[p];[b][p]paletteuse=dither=bayer:bayer_scale=3",
		o.FPS, o.Width)
	logf, err := os.CreateTemp("", "onceover-gif-*.log")
	if err != nil {
		return err
	}
	defer os.Remove(logf.Name())
	defer logf.Close()
	cmd := exec.Command("ffmpeg", "-y", "-v", "error",
		"-ss", fmt.Sprintf("%.3f", o.From),
		"-t", fmt.Sprintf("%.3f", o.Length),
		"-i", clipPath,
		"-vf", filter,
		"-loop", "0",
		outPath)
	cmd.Stderr = logf
	if err := cmd.Run(); err != nil {
		msg, _ := os.ReadFile(logf.Name())
		return fmt.Errorf("gif: %w: %s", err, strings.TrimSpace(string(msg)))
	}
	return nil
}
