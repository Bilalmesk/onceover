package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Bilalmesk/onceover/internal/guide"
	"github.com/Bilalmesk/onceover/internal/model"
	"github.com/Bilalmesk/onceover/internal/stepcut"
)

// A build starts only over a take whose events are on disk and not empty. The
// failure this catches is the one that cost a Windows run: a take whose events
// were never written, which used to surface as a missing file in the middle of
// a stage rather than as one line at the start.
func TestBuildRefusesATakeWithNoEvents(t *testing.T) {
	dir := t.TempDir()
	take := model.Take{Name: "empty", Width: 640, Height: 420, FPS: 24, DurationM: 1000, Start: 1000}
	b, _ := json.Marshal(take)
	if err := os.WriteFile(filepath.Join(dir, "take.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := buildTake(dir, buildOptions{Quiet: true, NoOCR: true, Only: "guide"})
	if err == nil {
		t.Fatal("a take with no events built without complaint")
	}
	if !strings.Contains(err.Error(), "events.jsonl is empty") {
		t.Fatalf("the error does not name the cause: %v", err)
	}
}

// The guide carries the date of the take, not the date of the build: a guide is
// a record of when something was done. This pins a take to a known instant and
// reads the guide, so a formatter that is a unit or a timezone out fails here
// instead of in a screenshot.
func TestGuideCarriesTheTakesOwnDate(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg on this machine")
	}
	dir := t.TempDir()
	start := time.Date(2024, time.March, 5, 12, 0, 0, 0, time.UTC)
	take := model.Take{Name: "dated", Width: 320, Height: 240, FPS: 10, DurationM: 1000,
		Start: start.UnixMilli()}
	b, _ := json.Marshal(take)
	if err := os.WriteFile(filepath.Join(dir, "take.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("ffmpeg", "-y", "-v", "error", "-f", "lavfi",
		"-i", "testsrc=size=320x240:rate=10", "-frames:v", "10",
		"-pix_fmt", "yuv420p", filepath.Join(dir, "source.mp4")).CombinedOutput(); err != nil {
		t.Fatalf("making a capture: %v: %s", err, out)
	}
	evs := []model.Event{
		{T: start.UnixMilli() + 200, Type: "click", X: 100, Y: 100, Button: 1, Name: "Text Editor"},
		{T: start.UnixMilli() + 400, Type: "click", X: 140, Y: 120, Button: 1, Name: "Edit"},
	}
	if err := model.SaveEvents(filepath.Join(dir, "events.jsonl"), evs); err != nil {
		t.Fatal(err)
	}

	if _, err := buildTake(dir, buildOptions{Quiet: true, NoOCR: true, Only: "guide"}); err != nil {
		t.Fatalf("building the guide: %v", err)
	}
	html, err := os.ReadFile(filepath.Join(dir, "out", "guide.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(html), "5 March 2024") {
		t.Fatalf("the guide does not carry the take's date (5 March 2024); it says: %s", dateIn(string(html)))
	}
	if strings.Contains(string(html), "1970") {
		t.Fatalf("the guide printed a zero date: %s", dateIn(string(html)))
	}
	// The Markdown is written by the same build, from the same steps, and it is
	// the copy a person pastes somewhere else - so it carries the date too, and
	// it names the pictures it links.
	md, err := os.ReadFile(filepath.Join(dir, "out", "guide.md"))
	if err != nil {
		t.Fatalf("the build wrote no guide.md: %v", err)
	}
	text := string(md)
	for _, want := range []string{"5 March 2024", "guide/step-01.png", "**"} {
		if !strings.Contains(text, want) {
			t.Fatalf("the markdown is missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "1970") {
		t.Fatalf("the markdown printed a zero date:\n%s", text)
	}
}

// dateIn pulls the meta line out of a guide so a failure shows what it said.
func dateIn(html string) string {
	i := strings.Index(html, `class="meta"`)
	if i < 0 {
		return "(no meta line)"
	}
	j := strings.Index(html[i:], "</div>")
	if j < 0 {
		return html[i:]
	}
	return html[i : i+j]
}

// The clip is the window at its own pixels. A capture upscaled to fill a 16:9
// frame is the same information spread over more pixels: softer, and with a
// quarter of the frame given to bars.
func TestClipIsTheWindowAtItsOwnSize(t *testing.T) {
	cases := []struct{ w, h, wantW, wantH int }{
		{686, 492, 746, 552},     // the window from the run: 686x492 plus the margin
		{640, 420, 700, 480},     // a small window stays small
		{1920, 1080, 1980, 1140}, // a full-HD window is not scaled
		{2560, 1440, 1980, 1140}, // a bigger one is scaled down to a 1080p card
	}
	for _, c := range cases {
		gw, gh := clipSize(c.w, c.h)
		if gw != c.wantW || gh != c.wantH {
			t.Fatalf("clipSize(%d,%d) = %dx%d, want %dx%d", c.w, c.h, gw, gh, c.wantW, c.wantH)
		}
		if gw%2 != 0 || gh%2 != 0 {
			t.Fatalf("clipSize(%d,%d) = %dx%d, which is odd", c.w, c.h, gw, gh)
		}
	}
}

// The short loop comes from the step whose frame is held longest, stays inside
// the clip, and asks for nothing when there is nothing to cut from.
func TestPreviewWindowPicksAHeldStep(t *testing.T) {
	steps := []guide.Step{{N: 1, Out: 500}, {N: 2, Out: 2000}, {N: 3, Out: 6000}}
	from, length := previewWindow(steps, 8.0)
	if from < 2.0 || from > 2.3 {
		t.Fatalf("the loop starts at %.2fs, want just after the step at 2.0s: %v", from, steps)
	}
	if length < 1.9 || length > 2.3 {
		t.Fatalf("the loop is %.2fs long, want about 2.2s", length)
	}
	if from+length > 8.0 {
		t.Fatalf("the loop runs past the end of the clip: %.2f + %.2f", from, length)
	}
	// A step that runs into the end of the clip gets what is left, not a
	// request ffmpeg has to pad.
	if from, length := previewWindow(steps, 6.5); from+length > 6.5 || length < 0.8 {
		t.Fatalf("the last step's loop is %.2f + %.2f of a 6.5s clip", from, length)
	}
	if _, length := previewWindow(nil, 10); length != 0 {
		t.Fatal("a take with no steps asked for a loop")
	}
	if _, length := previewWindow(steps, 0); length != 0 {
		t.Fatal("a clip with no length asked for a loop")
	}
}

// A video whose clock is behind the event clock must still produce shots that
// land on the action. This is the case that was invisible: the Windows take's
// video was 0.8 s behind, so every shot showed the moment after the click.
func TestShotsLandOnTheActionWhenTheVideoClockIsBehind(t *testing.T) {
	acts := []stepcut.Action{
		{N: 1, From: 2000, To: 2200, X: 100, Y: 100, Rect: [4]int{80, 90, 40, 20}},
		{N: 2, From: 4000, To: 4200, X: 300, Y: 200, Rect: [4]int{280, 190, 40, 20}},
	}
	// 800 ms behind: what the Windows take measured.
	shifted := shiftActions(acts, 800)
	if shifted[0].From != 1200 || shifted[1].From != 3200 {
		t.Fatalf("shifted actions start at %d and %d, want 1200 and 3200", shifted[0].From, shifted[1].From)
	}
	if acts[0].From != 2000 {
		t.Fatal("shifting changed the caller's actions in place")
	}
	// And a shift that would run off the front of the video stops at zero
	// rather than going negative.
	if got := shiftActions(acts, 3000); got[0].From != 0 {
		t.Fatalf("a shift past the start gave %d, want 0", got[0].From)
	}
	// No measurement means no shift at all.
	if got := shiftActions(acts, 0); &got[0] != &acts[0] {
		t.Fatal("an unmeasured clock copied the actions anyway")
	}
	// The floor moves with a measured offset, so the first step is not clamped
	// to a moment 800 ms after it happened.
	// The floor is the measured transition plus one frame, so the first frame of
	// the clip is the window rather than the moment it was arriving.
	opts := stepcut.Options{Open: 480, Lead: 220, Tail: 700, PullBack: 260, WindowFrom: 2002 - 800 + 33}
	shots := stepcut.Build(shifted, 800, 600, opts)
	if len(shots) == 0 {
		t.Fatal("no shots")
	}
	if shots[0].From > 1400 {
		t.Fatalf("the first shot starts at %d, want near the action at 1200", shots[0].From)
	}
}

// A source the clock cannot read stops the build. 0.1.2 printed "the source
// frames are not a shape this can read" and shipped anyway, so a feature that
// did nothing went out as if it worked; the sentence was treated as
// information. It is a failure, and this is the path where the video is fine
// for everything else and the measurement still cannot be taken.
func TestABuildFailsWhenTheClockCannotBeRead(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg on this machine")
	}
	dir := t.TempDir()
	start := time.Date(2024, time.March, 5, 12, 0, 0, 0, time.UTC)
	take := model.Take{Name: "short", Width: 320, Height: 240, FPS: 10, DurationM: 6000,
		Start: start.UnixMilli()}
	b, _ := json.Marshal(take)
	if err := os.WriteFile(filepath.Join(dir, "take.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	// A real one-second video, and a window that comes to the front five
	// seconds later: the measurement's window holds no frames at all.
	if out, err := exec.Command("ffmpeg", "-y", "-v", "error", "-f", "lavfi",
		"-i", "testsrc=size=320x240:rate=10", "-frames:v", "10", "-pix_fmt", "yuv420p",
		filepath.Join(dir, "source.mp4")).CombinedOutput(); err != nil {
		t.Fatalf("making a capture: %v: %s", err, out)
	}
	evs := []model.Event{
		{T: start.UnixMilli() + 5000, Type: "focus", Title: "Some window"},
		{T: start.UnixMilli() + 5100, Type: "click", X: 10, Y: 10, Button: 1},
	}
	if err := model.SaveEvents(filepath.Join(dir, "events.jsonl"), evs); err != nil {
		t.Fatal(err)
	}
	_, err := buildTake(dir, buildOptions{Quiet: true, NoOCR: true, Only: "clip"})
	if err == nil {
		t.Fatal("a build whose clock could not be read succeeded")
	}
	if !strings.Contains(err.Error(), "clock:") {
		t.Fatalf("the failure does not say it was the clock: %v", err)
	}
}
