//go:build windows

// Package session ties the two halves of a recording together: the frames and
// the events, started and stopped as one thing. It is what the Record button
// drives, so the window and the command line produce identical takes.
package session

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Bilalmesk/onceover/internal/capture"
	"github.com/Bilalmesk/onceover/internal/events"
	"github.com/Bilalmesk/onceover/internal/model"
	"github.com/Bilalmesk/onceover/internal/window"
)

// Session is a recording in progress.
type Session struct {
	dir   string
	cap   *capture.GDSession
	ev    *events.Recorder
	start int64
}

// Start begins recording into dir. onStop, when set, is called if the person
// presses the stop key, which is how a recording ends while this app is out of
// the way.
func Start(dir, name string, fps int, onStop func()) (*Session, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	c, err := capture.StartGD(capture.GDOptions{Dir: dir, FPS: fps, Name: name})
	if err != nil {
		return nil, err
	}
	ev, err := events.Start(0, 0)
	if err != nil {
		_, _ = c.Stop()
		return nil, err
	}
	if onStop != nil {
		ev.SetStopKey(onStop)
	}
	return &Session{dir: dir, cap: c, ev: ev, start: model.Now()}, nil
}

// Frames reports how much has been captured so far.
func (s *Session) Frames() int { return s.cap.Frames() }

// Stop ends the recording, cuts it down to the window the task happened in,
// writes the events and returns the take.
func (s *Session) Stop() (*model.Take, error) {
	evs := s.ev.Stop()
	take, err := s.cap.Stop()
	if err != nil {
		return nil, err
	}

	// The capture is of the whole desktop, because the window a person works in
	// is not known until they start working in it. By now it is: the artifact
	// should be of that window, not of the wallpaper and the taskbar around it.
	region, found := targetWindow(evs)
	// The events go in as they came out of the recorder. Reading them back off
	// disk here is how a missing write became a take with no crop: the file the
	// cut looked for had never been created, because this is where it would have
	// been created.
	cut, cerr := capture.CropTake(s.dir, capture.CropOptions{Region: region}, evs)
	switch {
	case cerr != nil:
		// A take that could not be cut is still a take: its events are written
		// unshifted so the build has something to work from. Losing the take
		// here would be the worse failure.
		fmt.Printf("crop: could not cut the take to the window: %v\n", cerr)
		if err := model.SaveEvents(filepath.Join(s.dir, "events.jsonl"), evs); err != nil {
			return nil, err
		}
	case cut != [4]int{}:
		// The cut rectangle is the drawn one made even, because the encoder
		// cannot take an odd width: say both, so a one-pixel difference is
		// explained by the line rather than left to be wondered about.
		fmt.Printf("crop: the task happened in %q; the take is %d,%d %dx%d (the window as drawn is %d,%d %dx%d)\n",
			targetTitle(evs), cut[0], cut[1], cut[2], cut[3], region[0], region[1], region[2], region[3])
		take.Width, take.Height = cut[2], cut[3]
	case found:
		fmt.Printf("crop: %v is not a usable region of the capture, so the take stays the whole screen\n", region)
	}
	return take, nil
}

// targetTitle is the window the person spent the take in: the title that was in
// front most often, with the document part trimmed off, the same way a guide is
// named after its application.
func targetTitle(evs []model.Event) string {
	ours := window.Title()
	counts := map[string]int{}
	for _, e := range evs {
		t := strings.TrimSpace(e.Title)
		if e.Type != "focus" || t == "" || t == ours {
			continue
		}
		if i := strings.LastIndex(t, " - "); i >= 0 {
			t = strings.TrimSpace(t[i+3:])
		}
		counts[t]++
	}
	best, n := "", 0
	for t, c := range counts {
		if c > n || (c == n && t < best) {
			best, n = t, c
		}
	}
	return best
}

// targetWindow finds the window the task happened in and where it is on screen.
// It says nothing when the take never left this app, so a take is never cut to
// a rectangle that was not a task.
func targetWindow(evs []model.Event) ([4]int, bool) {
	app := targetTitle(evs)
	if app == "" {
		fmt.Println("crop: no window was used during this take, so it stays the whole screen")
		return [4]int{}, false
	}
	hwnd, plainX, plainY, plainW, plainH, ok := window.FindWindow(app, "")
	if !ok {
		fmt.Printf("crop: %q was used, but no window of it is on screen now, so the take stays the whole screen\n", app)
		return [4]int{}, false
	}
	// The frame as it is drawn, not the rectangle Windows reserves for it: the
	// difference is the invisible border, and a take cut to the reservation
	// carries a strip of whatever was behind it.
	x, y, w, h := plainX, plainY, plainW, plainH
	if fr, ok := window.FrameRect(hwnd); ok {
		x, y, w, h = fr[0], fr[1], fr[2], fr[3]
	}
	fmt.Printf("crop: the window is at %d,%d %dx%d as drawn (GetWindowRect says %d,%d %dx%d)\n",
		x, y, w, h, plainX, plainY, plainW, plainH)
	// The window the task happened in is the one that was clicked in. A window
	// that merely had focus - a console behind the work, the shell - is not a
	// task, and cutting a take to it would be inventing one.
	for _, e := range evs {
		if e.Type == "click" && !e.Drop && e.X >= x && e.X < x+w && e.Y >= y && e.Y < y+h {
			return [4]int{x, y, w, h}, true
		}
	}
	fmt.Printf("crop: %q was in front, but nothing was clicked in it, so the take stays the whole screen\n", app)
	return [4]int{}, false
}
