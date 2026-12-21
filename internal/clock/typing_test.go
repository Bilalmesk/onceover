package clock

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// typingTake makes a video with a caret blinking in a field, and a glyph that
// appears at glyphAt seconds and stays. With glyphAt empty the caret blinks and
// nothing is ever typed.
func typingTake(t *testing.T, glyphAt string) string {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg on this machine")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "typing.mp4")
	filter := "color=c=0x404040:s=320x120:r=24:d=4," +
		"drawbox=x=40:y=40:w=2:h=16:color=white:t=fill:enable='lt(mod(n,16),8)'"
	if glyphAt != "" {
		filter += ",drawbox=x=60:y=40:w=10:h=16:color=white:t=fill:enable='gte(t," + glyphAt + ")'"
	}
	cmd := exec.Command("ffmpeg", "-y", "-v", "error", "-f", "lavfi", "-i", filter,
		"-pix_fmt", "yuv420p", out)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("making a test video: %v: %s", err, b)
	}
	return out
}

// A glyph at 2.0s and an event that says the typing began at 2.4s: the event
// clock runs 400 ms ahead of the video, and that is the number to report.
func TestFromTypingMeasuresTheGlyphsMoment(t *testing.T) {
	src := typingTake(t, "2.0")
	got, found, err := FromTyping(src, 2400, 24, []int{0, 0, 320, 120})
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatal("found nothing, want about 400 ms")
	}
	if got < 300 || got > 500 {
		t.Fatalf("measured %d ms, want about 400 (a glyph at 2.0s, an event at 2.4s)", got)
	}
}

// A caret that only blinks is not typing. Reporting a moment for it would put
// every step in a click-only take somewhere the person never typed.
func TestFromTypingIgnoresABlinkingCaret(t *testing.T) {
	src := typingTake(t, "")
	got, found, err := FromTyping(src, 2400, 24, []int{0, 0, 320, 120})
	if err != nil {
		t.Fatal(err)
	}
	if found {
		t.Fatalf("measured %d ms from a caret that only blinks, want nothing", got)
	}
}

// An epoch where a video time belongs is a caller's mistake, and it used to
// read as "no glyph found" - the same silence a broken take produces. It says
// what it is instead.
func TestFromTypingRefusesAnEpoch(t *testing.T) {
	if _, _, err := FromTyping("nowhere.mp4", 1797852344589, 24, nil); err == nil ||
		!strings.Contains(err.Error(), "epoch") {
		t.Fatalf("got %v, want an error naming the epoch", err)
	}
}
