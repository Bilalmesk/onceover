package capture

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Bilalmesk/onceover/internal/model"
)

// A take is captured from the whole desktop; what the artifact is made of is
// the window the task happened in. This is the cut, and the two things that go
// with it: the events move into the new origin, and a click that is not in the
// picture - the one that stopped the recording, chiefly - stops being a step.
func TestCropTakeCutsTheTaskAndDropsClicksOutside(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg on this machine")
	}
	dir := t.TempDir()
	if out, err := exec.Command(ff, "-y", "-v", "error", "-f", "lavfi",
		"-i", "testsrc=size=320x240:rate=10", "-frames:v", "10",
		"-pix_fmt", "yuv420p", filepath.Join(dir, "source.mp4")).CombinedOutput(); err != nil {
		t.Fatalf("making a capture: %v: %s", err, out)
	}
	take := model.Take{Name: "crop", Width: 320, Height: 240, FPS: 10, DurationM: 1000, Start: 1000}
	b, _ := json.Marshal(take)
	if err := os.WriteFile(filepath.Join(dir, "take.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	evs := []model.Event{
		{T: 1100, Type: "click", X: 50, Y: 50, Button: 1, Name: "Text Editor", Rect: []int{45, 45, 20, 10}},
		{T: 1200, Type: "click", X: 200, Y: 150, Button: 1, Drop: true}, // the operator stopping it
		{T: 1300, Type: "click", X: 300, Y: 220, Button: 1, Name: "Taskbar"},
		{T: 1400, Type: "type", X: 60, Y: 60, Text: "hi"},
	}
	region, err := CropTake(dir, CropOptions{Region: [4]int{40, 30, 200, 150}}, evs)
	if err != nil {
		t.Fatal(err)
	}
	if region != [4]int{40, 30, 200, 150} {
		t.Fatalf("region = %v, want the one asked for", region)
	}

	got := readTakeJSON(t, dir)
	if got.Width != 200 || got.Height != 150 {
		t.Fatalf("take is %dx%d, want 200x150", got.Width, got.Height)
	}

	// The frames themselves are the cut size, not the desktop's.
	raw, err := exec.Command(ff, "-v", "error", "-i", filepath.Join(dir, "source.mp4"),
		"-f", "rawvideo", "-pix_fmt", "rgb24", "-").Output()
	if err != nil {
		t.Fatalf("decoding the cut capture: %v", err)
	}
	if frame := 200 * 150 * 3; len(raw) == 0 || len(raw)%frame != 0 {
		t.Fatalf("the cut capture is %d bytes, which is not whole 200x150 frames", len(raw))
	}

	after, err := model.LoadEvents(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 2 {
		t.Fatalf("kept %d events, want the click in the picture and the typing: %+v", len(after), after)
	}
	if after[0].Type != "click" || after[0].X != 10 || after[0].Y != 20 {
		t.Fatalf("the click is at %d,%d, want 10,20 in the cut's own origin", after[0].X, after[0].Y)
	}
	if after[0].Name != "Text Editor" {
		t.Fatalf("the click lost the control's name: %+v", after[0])
	}
	if len(after[0].Rect) != 4 || after[0].Rect[0] != 5 || after[0].Rect[1] != 15 {
		t.Fatalf("the control's rectangle is %v, want it moved to 5,15", after[0].Rect)
	}
	if after[1].Type != "type" || after[1].X != 20 || after[1].Y != 30 || after[1].Text != "hi" {
		t.Fatalf("the typing is %+v, want it at 20,30", after[1])
	}
}

// A region that is not a real part of the picture is refused: a take cut to a
// sliver is worse than a take of the whole desktop.
func TestClampRegionRefusesWhatIsNotAPicture(t *testing.T) {
	cases := []struct {
		name string
		r    [4]int
		want bool
	}{
		{"nothing asked for", [4]int{}, false},
		{"a sliver", [4]int{10, 10, 40, 30}, false},
		{"off the frame", [4]int{900, 900, 300, 200}, false},
		{"the whole picture", [4]int{0, 0, 1024, 768}, false},
		{"a window in the middle", [4]int{100, 80, 700, 500}, true},
		{"a window hanging off the edge", [4]int{600, 500, 700, 500}, true},
	}
	for _, c := range cases {
		got, ok := clampRegion(c.r, 1024, 768)
		if ok != c.want {
			t.Fatalf("%s: kept=%v want %v (region %v)", c.name, ok, c.want, got)
		}
		if ok && (got[2]%2 != 0 || got[3]%2 != 0 || got[0]%2 != 0 || got[1]%2 != 0) {
			t.Fatalf("%s: %v is not even, which the encoder cannot take", c.name, got)
		}
		if ok && (got[0]+got[2] > 1024 || got[1]+got[3] > 768) {
			t.Fatalf("%s: %v reaches past the capture", c.name, got)
		}
	}
}

func readTakeJSON(t *testing.T, dir string) model.Take {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "take.json"))
	if err != nil {
		t.Fatal(err)
	}
	var tk model.Take
	if err := json.Unmarshal(b, &tk); err != nil {
		t.Fatal(err)
	}
	return tk
}

// The cut is inside the window as it is drawn, never outside it: a pixel of the
// desktop down the edge of a picture is a promise broken, and the pictures are
// shown at a size where two pixels read as a window that does not sit flush.
func TestTheCutStaysInsideTheWindow(t *testing.T) {
	// The rectangle the last real run printed: 47,40 686x493.
	drawn := [4]int{47, 40, 686, 493}
	got, ok := clampRegion(drawn, 1024, 768)
	if !ok {
		t.Fatalf("the window %v was refused", drawn)
	}
	if got[0] < drawn[0] || got[1] < drawn[1] ||
		got[0]+got[2] > drawn[0]+drawn[2] || got[1]+got[3] > drawn[1]+drawn[3] {
		t.Fatalf("the cut %v is not inside the window %v", got, drawn)
	}
	if lost := (got[0] - drawn[0]) + (drawn[0] + drawn[2] - got[0] - got[2]); lost > 4 {
		t.Fatalf("the cut %v loses %d pixels across the width of %v", got, lost, drawn)
	}
	if lost := (got[1] - drawn[1]) + (drawn[1] + drawn[3] - got[1] - got[3]); lost > 4 {
		t.Fatalf("the cut %v loses %d pixels down the height of %v", got, lost, drawn)
	}
	for i, v := range got {
		if v%2 != 0 {
			t.Fatalf("the cut %v has an odd value at %d", got, i)
		}
	}
	// An odd origin moves in, not out.
	got, ok = clampRegion([4]int{101, 61, 500, 400}, 1024, 768)
	if !ok || got[0] < 101 || got[1] < 61 {
		t.Fatalf("an odd origin moved the cut outside the window: %v", got)
	}
}

// The left edge of a take is the window's own border, not a strip of whatever
// was behind the window. This is the measurement that says which: a window's
// border does not continue the desktop beside it, so a region whose edge column
// matches the column outside it on most rows is carrying the desktop.
func TestLeftEdgePercentSeesTheDesktopBehind(t *testing.T) {
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg on this machine")
	}
	dir := t.TempDir()
	// A flat background for the first 40 columns - the "desktop" - and a
	// different colour after it, which stands in for the window.
	if out, err := exec.Command(ff, "-y", "-v", "error", "-f", "lavfi",
		"-i", "color=c=red:size=320x240:rate=10",
		"-vf", "drawbox=x=40:y=0:w=280:h=240:color=blue:t=fill",
		"-frames:v", "2", "-pix_fmt", "yuv420p",
		filepath.Join(dir, "source.mp4")).CombinedOutput(); err != nil {
		t.Fatalf("making a capture: %v: %s", err, out)
	}

	// Starting inside the desktop: every row matches the column outside it.
	desktop, _, _, err := LeftEdge(dir, [4]int{20, 0, 100, 100}, 320)
	if err != nil {
		t.Fatal(err)
	}
	if desktop < 90 {
		t.Fatalf("a region starting on the desktop matched on only %d%% of rows", desktop)
	}

	// Starting on the window's own edge: the column outside is the desktop and
	// the column inside is the window, so almost no row matches.
	window, _, _, err := LeftEdge(dir, [4]int{40, 0, 100, 100}, 320)
	if err != nil {
		t.Fatal(err)
	}
	if window > 10 {
		t.Fatalf("a region starting on the window matched the desktop on %d%% of rows", window)
	}

	// The rectangle a real take asks about is odd in both directions before it
	// is made even for the encoder: 493 rows, from an odd row. The filter
	// rounds both, and a measurement that then asked for more rows than the
	// strip has would report itself broken instead of reporting the edge.
	odd, _, _, err := LeftEdge(dir, [4]int{40, 1, 100, 101}, 320)
	if err != nil {
		t.Fatalf("an odd rectangle could not be measured: %v", err)
	}
	if odd > 10 {
		t.Fatalf("an odd rectangle starting on the window matched the desktop on %d%% of rows", odd)
	}
}
