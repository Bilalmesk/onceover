// Package clock measures how far a recording's event stamps run ahead of the
// picture it recorded.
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
	"math"
	"os/exec"
	"strings"
)

// probe asks the file for its own pixel dimensions.
func probe(source string) (int, int, error) {
	cmd := exec.Command("ffprobe", "-v", "error", "-select_streams", "v:0",
		"-show_entries", "stream=width,height", "-of", "csv=p=0", source)
	out, err := cmd.Output()
	if err != nil {
		return 0, 0, fmt.Errorf("reading the source's size: %w", err)
	}
	var w, h int
	if _, err := fmt.Sscanf(strings.TrimSpace(string(out)), "%d,%d", &w, &h); err != nil || w <= 0 || h <= 0 {
		return 0, 0, fmt.Errorf("the source's size is %q, which is not a size", strings.TrimSpace(string(out)))
	}
	return w, h, nil
}

// minDiff is what counts as "the picture changed": a window switch changes
// most of the picture, motion inside a window changes a little of it. 25 out of
// 255 sits between the two, so a busy take is not mistaken for a window switch.
//
// One number for the whole package, because the offset and the clip's start are
// two questions about the same event - the moment this window became the window
// the take is of - and two thresholds would let them disagree about when that
// was.
const minDiff = 25.0

// readFrames reads spanMs of the source from fromMs as grey frames this wide,
// and returns the bytes with the size of one frame in them.
//
// The scaled height comes from the source's own shape, rounded to an even
// number the way the filter does. Guessing it from a list of common heights
// failed on the first real take: 2134400 bytes of frames is 160 wide and 115
// high, which no list of guesses had.
func readFrames(source string, fromMs int64, spanMs, fps, width int) ([]byte, int, error) {
	srcW, srcH, err := probe(source)
	if err != nil {
		return nil, 0, err
	}
	height := int(math.Round(float64(srcH) / float64(srcW) * float64(width)))
	if height%2 != 0 {
		height++
	}
	// -ss after -i: an input seek lands on the keyframe before the moment, and
	// the first frame it hands back can be one already past the change this is
	// looking for. That is not a small error: Drawn asked at 1725 ms of a take
	// whose window appears at 1750 returned "nothing changed", so the clip kept
	// a start that showed the console for its first frame.
	args := []string{"-v", "error",
		"-i", source,
		"-ss", fmt.Sprintf("%.3f", float64(fromMs)/1000),
		"-t", fmt.Sprintf("%d", spanMs),
		"-vf", fmt.Sprintf("fps=%d,scale=%d:%d,format=gray", fps, width, height),
		"-f", "rawvideo", "-"}
	cmd := exec.Command("ffmpeg", args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, 0, fmt.Errorf("reading the source: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	if len(out) == 0 {
		return nil, 0, fmt.Errorf("the source has no frames at %d ms", fromMs)
	}
	frameSize := width * height
	if frameSize == 0 || len(out)%frameSize != 0 {
		return nil, 0, fmt.Errorf("the source's frames are not %dx%d grey (%d bytes)", width, height, len(out))
	}
	return out, frameSize, nil
}

// Drawn returns the moment in the video at which the picture first changed from
// what it was at fromMs.
//
// The event clock says when the take's window came to the front, not when it was
// drawn: on the Windows take the window had focus at 0.8 s and was still a black
// rectangle at 1.0 s, so a clip that opened at the floor the events give opened
// on a window that was not there yet. This is the source's own answer to when it
// appeared, and it uses minDiff so that "the picture changed" means the same
// thing here as it does to Measure.
//
// It returns 0 and no error when nothing changes, which is the ordinary case of
// a window that was already drawn: no moment to find is not a failure.
func Drawn(source string, fromMs int64) (int64, error) {
	const (
		fps   = 20
		width = 160
		reach = 2500 // ms to watch from where the clip would otherwise start
	)
	// Decoded from the start, not sought to: a seek is the one thing here that
	// can be wrong by a frame without saying so. Asked at 1725 ms of a take
	// whose window appears at 1750, a sought read handed back a frame already
	// past the change and answered "nothing changed" - so the clip kept a start
	// that showed the console for its first frame, and the check downstream
	// caught it instead of this. A take is seconds long; reading all of it costs
	// nothing and cannot land on the wrong frame.
	out, frameSize, err := allFrames(source, fps, width)
	if err != nil {
		return 0, err
	}
	frames := len(out) / frameSize
	if frames < 2 {
		return 0, nil
	}
	start := int(fromMs * int64(fps) / 1000)
	if start < 0 {
		start = 0
	}
	// Past the end is not "nothing changed": it is a build whose start is not in
	// the capture at all, and carrying on would cut a clip from a video that
	// does not contain it. That is a defect in the build and it stops.
	if start >= frames {
		return 0, fmt.Errorf("the source has no frames at %d ms: it is %d frames, %.2fs", fromMs, frames, float64(frames)/float64(fps))
	}
	if start >= frames-1 {
		return 0, nil
	}
	end := start + reach*fps/1000
	if end > frames {
		end = frames
	}
	first := out[start*frameSize : (start+1)*frameSize]
	for i := start + 1; i < end; i++ {
		cur := out[i*frameSize : (i+1)*frameSize]
		var sum float64
		for j := range first {
			d := int(first[j]) - int(cur[j])
			if d < 0 {
				d = -d
			}
			sum += float64(d)
		}
		if sum/float64(len(first)) >= minDiff {
			// The frame's own timestamp, so the answer does not depend on where
			// a seek landed.
			return int64(float64(i) / float64(fps) * 1000), nil
		}
	}
	return 0, nil
}

// allFrames reads the whole source as grey frames this wide, from the start.
func allFrames(source string, fps, width int) ([]byte, int, error) {
	srcW, srcH, err := probe(source)
	if err != nil {
		return nil, 0, err
	}
	height := int(math.Round(float64(srcH) / float64(srcW) * float64(width)))
	if height%2 != 0 {
		height++
	}
	args := []string{"-v", "error",
		"-i", source,
		"-vf", fmt.Sprintf("fps=%d,scale=%d:%d,format=gray", fps, width, height),
		"-f", "rawvideo", "-"}
	cmd := exec.Command("ffmpeg", args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, 0, fmt.Errorf("reading the source: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	if len(out) == 0 {
		return nil, 0, fmt.Errorf("the source has no frames")
	}
	frameSize := width * height
	if frameSize == 0 || len(out)%frameSize != 0 {
		return nil, 0, fmt.Errorf("the source's frames are not %dx%d grey (%d bytes)", width, height, len(out))
	}
	return out, frameSize, nil
}

// Measure returns how many milliseconds the event clock runs ahead of the video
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
	out, frameSize, err := readFrames(source, from, span, fps, width)
	if err != nil {
		return 0, err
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
