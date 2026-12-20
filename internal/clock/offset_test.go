package clock

import (
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

// A video that switches from one flat colour to another at a known moment,
// played against an event clock that says the switch happened somewhere else.
// The measurement has to find the video's own moment, not the event's.
func offsetTake(t *testing.T, switchAt float64, size string) string {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg on this machine")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "source.mp4")
	// Black for switchAt seconds, then white: the largest change a frame pair
	// can have.
	filter := "color=c=black:s=" + size + ":r=20:d=6,drawbox=x=0:y=0:w=iw:h=ih:color=white:t=fill:enable='gte(t," +
		ffmpegNum(switchAt) + ")'"
	cmd := exec.Command("ffmpeg", "-y", "-v", "error", "-f", "lavfi", "-i", filter,
		"-pix_fmt", "yuv420p", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("making a test video: %v: %s", err, b)
	}
	return out
}

func ffmpegNum(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// A change at 1.2s in the video, an event that says 2.0s: the video is 0.8s
// behind, and the measurement must say so within a frame or two.
func TestMeasureFindsTheVideosOwnMoment(t *testing.T) {
	src := offsetTake(t, 1.2, "320x180")
	got, err := Measure(src, 2000)
	if err != nil {
		t.Fatal(err)
	}
	if got < 700 || got > 900 {
		t.Fatalf("measured %d ms, want about 800 (a change at 1.2s, an event at 2.0s)", got)
	}
}

// A take whose video never switches windows has no change to measure, and a
// made-up offset would be worse than none: it must report zero, not an error
// and not a guess.
func TestMeasureReportsNothingWhenNothingChanged(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg on this machine")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "flat.mp4")
	cmd := exec.Command("ffmpeg", "-y", "-v", "error", "-f", "lavfi",
		"-i", "color=c=gray:s=320x180:r=20:d=6", "-pix_fmt", "yuv420p", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("making a flat video: %v: %s", err, b)
	}
	got, err := Measure(out, 2000)
	if err != nil {
		t.Fatal(err)
	}
	if got != 0 {
		t.Fatalf("measured %d ms on a video that never changes", got)
	}
}

func TestMeasureSaysWhenThereIsNoSource(t *testing.T) {
	if _, err := Measure(filepath.Join(t.TempDir(), "missing.mp4"), 1000); err == nil {
		t.Fatal("a missing source measured cleanly")
	}
}

// The shape that broke it: the Windows take is 684x492, which scales to 160x115
// at the width this reads at. The first version guessed the height from a list
// of common ones and failed on the first real take with "the source frames are
// not a shape this can read (2134400 bytes)".
func TestMeasureReadsATakeThatIsNotSixteenByNine(t *testing.T) {
	src := offsetTake(t, 1.2, "684x492")
	got, err := Measure(src, 2000)
	if err != nil {
		t.Fatalf("a 684x492 take could not be read: %v", err)
	}
	if got < 700 || got > 900 {
		t.Fatalf("measured %d ms on a 684x492 take, want about 800", got)
	}
}
