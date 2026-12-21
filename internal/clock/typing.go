package clock

import (
	"fmt"
	"os/exec"
	"strings"
)

// The offset, measured at the one moment that can measure it.
//
// This package used to measure the offset from the event that says the take's
// window came to the front, and that event is stamped after the window has been
// drawn. On two Windows takes the switch is in the picture 76 ms and 277 ms
// before the event that says it happened, while every action event on those
// same takes agrees with the picture within a frame or two. So the number being
// subtracted from every step was the notification's lateness, not the video's,
// and every step was placed that much early.
//
// Typing is the one action whose latency has a physical bound: a glyph is in
// the frame after its keystroke, not a few hundred milliseconds later. Measuring
// there measures the video rather than another hook's timing.
const (
	// changedPixels is what counts as a glyph's worth of change. A caret is 36
	// pixels on both real takes; the first glyph of "invoice 4821" is 92.
	changedPixels = 50
	// stillThere is how many frames later the change must still be present. A
	// caret blink or an encoder blip is undone by then; a glyph is not.
	stillThere = 2
	// pixelThreshold is how far a pixel has to move to count as changed, the
	// same 40 the clip check uses.
	pixelThreshold = 40
	// typingLead and typingSpan are the window searched around the keystroke.
	typingLead = 500
	typingSpan = 1200
)

// FromTyping returns how far the event clock runs ahead of the video, measured
// at the first glyph of a run of typing that began at startMs, and whether it
// could measure that at all.
//
// startMs is a time in the video's own clock - the event time minus the take's
// start epoch - not an epoch. An epoch here is a seek to 1.79 billion seconds,
// which is how this returned "only 0 frames around the keystroke" on its first
// real run.
//
// box is the field's rectangle in the source's own pixels. An empty or unusable
// box means the whole frame, which is noisier but still better than a number
// nobody measured.
func FromTyping(source string, startMs int64, fps int, box []int) (int64, bool, error) {
	if fps <= 0 {
		fps = 24
	}
	// A video time of more than a hundred billion milliseconds is a year 5138
	// capture; in practice it is an epoch handed in where a video time belongs,
	// which seeks past the end and reads nothing. Say so instead of reporting
	// that the glyph was not found.
	if startMs > 1e11 {
		return 0, false, fmt.Errorf("the keystroke is at %d ms, which is an epoch rather than a time in the video", startMs)
	}
	from := startMs - typingLead
	if from < 0 {
		from = 0
	}
	frames, err := greyFrames(source, from, typingSpan, fps, box)
	if err != nil {
		return 0, false, err
	}
	if len(frames) < stillThere+3 {
		return 0, false, fmt.Errorf("only %d frames around the keystroke, too few to find the glyph", len(frames))
	}
	base := int((startMs - from) * int64(fps) / 1000)
	best := -1
	for i := 1; i+stillThere < len(frames); i++ {
		// The change arrives at frame i and is still there `stillThere` frames
		// later. Arriving is frames[i-1] against frames[i]; staying is
		// frames[i-1] against frames[i+stillThere], which a blink cannot do.
		if changed(frames[i-1], frames[i]) < changedPixels {
			continue
		}
		if changed(frames[i-1], frames[i+stillThere]) < changedPixels {
			continue
		}
		// The nearest one to where the event says it happened, so a click that
		// put the caret in the field is not mistaken for the typing.
		if best < 0 || abs(i-base) < abs(best-base) {
			best = i
		}
	}
	if best < 0 {
		return 0, false, nil
	}
	videoMs := from + int64(best)*1000/int64(fps)
	off := startMs - videoMs
	// A glyph is in the frame after its keystroke. A first change hundreds of
	// milliseconds later is not that glyph: the capture did not update while the
	// person typed, and the change found is a repaint. Run 50795408359 has one -
	// its whole picture is flat from 2.08s to 3.0s while the take says eleven
	// characters were typed in it - and measuring there said the video lagged
	// 458 ms, which placed every step half a second late.
	if off < -250 || off > 250 {
		return 0, false, nil
	}
	return off, true, nil
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// greyFrames reads spanMs of the source from fromMs as grey frames cropped to
// box, at fps.
func greyFrames(source string, fromMs int64, spanMs, fps int, box []int) ([][]byte, error) {
	vf := "format=gray"
	w, h := 0, 0
	if len(box) == 4 && box[2] > 0 && box[3] > 0 {
		w, h = box[2], box[3]
		vf = fmt.Sprintf("crop=%d:%d:%d:%d,format=gray", box[2], box[3], box[0], box[1])
	} else {
		var err error
		w, h, err = probe(source)
		if err != nil {
			return nil, err
		}
	}
	// -ss after -i, so the seek decodes to the frame rather than to the nearest
	// keyframe: this number is a frame's width of precision and an input seek
	// can move it by one, which is 42 ms at 24 fps.
	args := []string{"-v", "error",
		"-i", source,
		"-ss", fmt.Sprintf("%.3f", float64(fromMs)/1000),
		"-t", fmt.Sprintf("%.3f", float64(spanMs)/1000),
		"-vf", vf,
		"-f", "rawvideo", "-"}
	cmd := exec.Command("ffmpeg", args...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("reading the source: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	size := w * h
	if size <= 0 {
		return nil, fmt.Errorf("the field's rectangle is %dx%d", w, h)
	}
	if len(out)%size != 0 {
		return nil, fmt.Errorf("the source's frames are not %dx%d grey (%d bytes)", w, h, len(out))
	}
	frames := make([][]byte, 0, len(out)/size)
	for i := 0; i+size <= len(out); i += size {
		frames = append(frames, out[i:i+size])
	}
	return frames, nil
}

// changed counts the pixels that differ by more than pixelThreshold.
func changed(a, b []byte) int {
	n := 0
	for i := range a {
		d := int(a[i]) - int(b[i])
		if d < 0 {
			d = -d
		}
		if d > pixelThreshold {
			n++
		}
	}
	return n
}
