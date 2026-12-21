//go:build windows

// Package session ties the two halves of a recording together: the frames and
// the events, started and stopped as one thing. It is what the Record button
// drives, so the window and the command line produce identical takes.
package session

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Bilalmesk/onceover/internal/capture"
	"github.com/Bilalmesk/onceover/internal/events"
	"github.com/Bilalmesk/onceover/internal/logline"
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
	region, windowName, found := targetWindow(evs)
	// The rectangle comes from where Windows says the window is now, and the
	// frames were taken while the person worked. Those can disagree by a few
	// pixels - a window that moved, a frame bound that rounds - and a crop that
	// is a few pixels wide carries a strip of the desktop into a video of
	// somebody's work. So the take's own left edge is checked against the
	// pixels beside it, and moved inwards when it is the desktop.
	region, edgeLine := checkLeftEdge(s.dir, region, found, take.Width)
	if edgeLine != "" {
		fmt.Println(edgeLine)
	}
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
		fmt.Println(logline.Cut(windowName, cut, region))
		take.Width, take.Height = cut[2], cut[3]
	case found:
		fmt.Printf("crop: %v is not a usable region of the capture, so the take stays the whole screen\n", region)
	}
	// A stall that ran through a typing run is not a quiet screen. The take
	// cannot show what the person typed, and a guide made from it would show a
	// field that fills in at the end - the one thing this app exists to prevent.
	// The files stay on disk, because they are the evidence; the recording
	// fails, here, where the person is still looking at it.
	for _, st := range take.Stalls {
		for _, e := range evs {
			if e.Type != "type" || e.End <= e.T {
				continue
			}
			from, to := e.T-take.Start, e.End-take.Start
			if to > st[0] && from < st[1] {
				return take, fmt.Errorf("the capture stopped seeing the screen for %.2fs (%.2fs to %.2fs into the take) while you were typing (%.2fs to %.2fs): this take cannot show the typing, so it was not kept as one - the files are in %s",
					float64(st[1]-st[0])/1000, float64(st[0])/1000, float64(st[1])/1000,
					float64(from)/1000, float64(to)/1000, s.dir)
			}
		}
	}
	return take, nil
}

// checkLeftEdge moves a region inwards until its left edge is the window's own,
// and returns the line that says what it found. It moves in twos, because the
// encoder cannot take an odd width, and it gives up rather than eating the
// window when the check never comes back clean.
func checkLeftEdge(dir string, region [4]int, found bool, width int) ([4]int, string) {
	if !found || region[2] <= 0 {
		return region, ""
	}
	if region[0] < 2 {
		// A maximised window has no column outside it. Saying so is the honest
		// answer; passing by default would make the check worthless on the
		// commonest window state there is, and failing the build for it would
		// make the check red for something nobody can fix.
		return region, logline.EdgeNoOutside(region)
	}
	percent, distinct, away, err := capture.LeftEdge(dir, region, width)
	if err != nil {
		return region, logline.EdgeUnknown(err)
	}
	// It measures and reports; it does not move the cut. It used to, on the
	// theory that a column with many colours was wallpaper rather than a
	// window's border - and a real take showed the theory is wrong: the window's
	// own left edge had 353 colours down it, because a window's edge is
	// anti-aliased and rounded, not a flat line. So the numbers are printed and
	// the verdict is the numbers': an edge that matches the desktop beside it or
	// elsewhere on the frame is called desktop, and one that does neither is
	// called the window's own.
	return region, logline.Edge(region, percent, distinct, away)
}

// targetWindow finds the window the task happened in and where it is on screen.
// It says nothing when the take never left this app, so a take is never cut to
// a rectangle that was not a task.
func targetWindow(evs []model.Event) ([4]int, string, bool) {
	// The window the task happened in is the window the first real click went
	// to. The system is asked which window a click at that point would go to,
	// instead of a vote over the titles in the event stream: the vote counted
	// focus events, so a console window that merely had focus behind the work
	// could win it, and every click on the work is inside a window behind it -
	// the take was cut to the console and its picture was of the wrong thing.
	//
	// A click on a child control reports the child, so what is cut to is the
	// top-level ancestor of the handle that comes back.
	var (
		hwnd   uintptr
		title  string
		cx, cy int
	)
	// A take recorded since the click started carrying its window has the answer
	// already: the handle read at the moment of the click, not at stop time.
	old := true
	for _, e := range evs {
		if e.Type != "click" || e.Drop || e.Win == 0 {
			continue
		}
		old = false
		// The window the click went to, or the window that owns it: a click on a
		// menu item lands in the menu, and a menu is gone the moment it closes.
		for _, cand := range []struct {
			h    uintptr
			rect []int
		}{{uintptr(e.Win), e.WinRect}, {uintptr(e.WinOwner), e.WinOwnerRect}} {
			if cand.h == 0 || window.IsOurWindow(cand.h) {
				continue
			}
			plain, ok := window.RectOf(cand.h)
			if !ok {
				continue
			}
			// Handles are reused: a window that still resolves may not be the
			// one that was clicked, and cutting to a stranger's frame is worse
			// than cutting to nothing.
			if pid := window.PidOf(cand.h); e.WinPid != 0 && pid != 0 && pid != e.WinPid {
				fmt.Printf("crop: the handle clicked at %d,%d belongs to another program now, so the take stays the whole screen\n", e.X, e.Y)
				return [4]int{}, "", false
			}
			// The rectangle at the click against the rectangle now: any difference
			// is a move at any distance. A point-in-rectangle test misses a window
			// dragged thirty pixels and fires on a dropdown that hangs below its
			// combobox, where nothing moved at all.
			// Each candidate against its own rectangle: a menu and its owner never
			// have the same rectangle, so comparing the owner with the menu's
			// would call every menu click a move.
			if len(cand.rect) == 4 && (plain[0] != cand.rect[0] || plain[1] != cand.rect[1] ||
				plain[2] != cand.rect[2] || plain[3] != cand.rect[3]) {
				fmt.Printf("crop: the window %q was at %d,%d %dx%d when it was clicked and is at %d,%d %dx%d now, so the take stays the whole screen\n",
					e.WinTitle, cand.rect[0], cand.rect[1], cand.rect[2], cand.rect[3],
					plain[0], plain[1], plain[2], plain[3])
				return [4]int{}, "", false
			}
			x, y, w, hh := plain[0], plain[1], plain[2], plain[3]
			if fr, ok := window.FrameRect(cand.h); ok {
				x, y, w, hh = fr[0], fr[1], fr[2], fr[3]
			}
			fmt.Println(logline.Drawn([4]int{x, y, w, hh}, plain))
			title := e.WinTitle
			if cand.h != uintptr(e.Win) {
				title = window.TitleOf(cand.h)
			}
			return [4]int{x, y, w, hh}, title, true
		}
		fmt.Printf("crop: the window %q that the first click went to has closed, so the take stays the whole screen\n", e.WinTitle)
		return [4]int{}, "", false
	}
	if old {
		fmt.Println("crop: this take was recorded before clicks carried their window, so the window is the one under the first click now")
	}
	for _, e := range evs {
		if e.Type != "click" || e.Drop {
			continue
		}
		h, _, t, _, _ := window.WindowUnder(e.X, e.Y)
		if h == 0 {
			fmt.Printf("crop: nothing is on screen at %d,%d, where the first click landed, so the take stays the whole screen\n", e.X, e.Y)
			return [4]int{}, "", false
		}
		h = window.Root(h)
		if h == 0 || window.IsOurWindow(h) {
			continue
		}
		// The title of the window that was cut to, not of the control the click
		// landed on: a control has no title, and a log naming "" is a log that
		// names nothing.
		title = window.TitleOf(h)
		if title == "" {
			title = t
		}
		hwnd, cx, cy = h, e.X, e.Y
		break
	}
	if hwnd == 0 {
		fmt.Println("crop: every click landed in this app or nowhere, so the take stays the whole screen")
		return [4]int{}, "", false
	}
	plain, ok := window.RectOf(hwnd)
	if !ok {
		fmt.Printf("crop: the window %q that was clicked at %d,%d is gone now, so the take stays the whole screen\n", title, cx, cy)
		return [4]int{}, "", false
	}
	// The frame as it is drawn, not the rectangle Windows reserves for it: the
	// difference is the invisible border, and a take cut to the reservation
	// carries a strip of whatever was behind it.
	x, y, w, h := plain[0], plain[1], plain[2], plain[3]
	if fr, ok := window.FrameRect(hwnd); ok {
		x, y, w, h = fr[0], fr[1], fr[2], fr[3]
	}
	fmt.Println(logline.Drawn([4]int{x, y, w, h}, plain))
	return [4]int{x, y, w, h}, title, true
}
