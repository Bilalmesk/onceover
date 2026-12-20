// Package clock measures how far a recording's video is behind the take's own
// event clock.
//
// The two are not the same clock. The events are stamped when they happen; the
// video's first frame is whenever the encoder started writing, which on Windows
// is a few hundred milliseconds later than the recorder thinks. Nothing notices
// until a step's shot lands on the moment after the click instead of the click:
// a guide that is subtly wrong, in a way only someone who already knows the app
// can see.
package clock

import (
	"fmt"
	"os/exec"
	"strings"
)

// Measure returns how many milliseconds the video's time is behind the event
// clock, given the event time at which the take's window came to the front.
//
// It finds that moment in the video rather than trusting a constant: the
// picture changes from one window to another, which is the largest frame-to-
// frame change in the seconds around it, and the difference between where it
// happens in the video and where the event says it happened is the offset for
// this take. A constant would be a number tuned on one machine and wrong on the
// next; a measurement survives capture start jitter.
//
// It returns 0 and no error when there is no clear change to find - a take that
// never switched windows - because a made-up offset is worse than none.
func Measure(source string, windowFromMs int64) (int64, error) {
	const (
		fps   = 20
		width = 160
		reach = 3000 // ms either side of the event to look in
		// A window switch changes most of the picture; motion inside a window
		// changes a little of it. 25 out of 255 sits between the two, so a busy
		// take is not mistaken for a window switch.
		minDiff = 25.0
		// An encoder that starts late starts a little late. A measurement
		// outside this range is not a clock offset, it is something else moving.
		minOff = -500
		maxOff = 2500
	)
	from := windowFromMs - reach
	if from < 0 {
		from = 0
	}
	span := (reach*2)/1000 + 1
	args := []string{"-v", "error",
		"-ss", fmt.Sprintf("%.3f", float64(from)/1000),
		"-t", fmt.Sprintf("%d", span),
		"-i", source,
		"-vf", fmt.Sprintf("fps=%d,scale=%d:-2,format=gray", fps, width),
		"-f", "rawvideo", "-"}
	cmd := exec.Command("ffmpeg", args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return 0, fmt.Errorf("reading the source: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	frameSize := 0
	// The height comes from the width and the aspect the filter kept; ask the
	// first frame's length instead of guessing it.
	if len(out) == 0 {
		return 0, fmt.Errorf("the source has no frames in the %d ms around the window", reach)
	}
	// scale=W:-2 keeps the aspect; try the shapes a 16:9 and a 4:3 source make.
	for _, h := range []int{90, 120, 96, 100, 108} {
		if len(out)%(width*h) == 0 {
			frameSize = width * h
			break
		}
	}
	if frameSize == 0 {
		return 0, fmt.Errorf("the source frames are not a shape this can read (%d bytes)", len(out))
	}
	frames := len(out) / frameSize
	if frames < 3 {
		return 0, fmt.Errorf("only %d frames around the window, too few to find the change", frames)
	}
	best, bestAt := 0.0, -1
	for i := 1; i < frames; i++ {
		a := out[(i-1)*frameSize : i*frameSize]
		b := out[i*frameSize : (i+1)*frameSize]
		var sum float64
		for j := range a {
			d := int(a[j]) - int(b[j])
			if d < 0 {
				d = -d
			}
			sum += float64(d)
		}
		mean := sum / float64(len(a))
		if mean > best {
			best, bestAt = mean, i
		}
	}
	if bestAt < 0 || best < minDiff {
		return 0, nil // nothing changed: no offset to measure, not an error
	}
	// The change is between frame bestAt-1 and bestAt; the midpoint of that
	// step is the best estimate of when it happened.
	videoMs := int64(from) + int64((float64(bestAt)-0.5)/fps*1000)
	off := windowFromMs - videoMs
	if off < minOff || off > maxOff {
		return 0, nil // a change, but not one this can call a clock offset
	}
	return off, nil
}
