// Package model holds the on-disk types shared by the recorder, the camera,
// the renderer and the guide builder. One take is a directory: take.json,
// source.mp4, events.jsonl.
package model

import (
	"bufio"
	"encoding/json"
	"os"
	"sort"
	"time"
)

// Event is one thing that happened on screen. T is milliseconds since the
// Unix epoch so a recorder and a driver can write to the same file without
// agreeing on a zero point; the take normalises to relative time on load.
type Event struct {
	T      int64  `json:"t"`                // epoch milliseconds
	Type   string `json:"type"`             // move|click|scroll|key|type|focus|drag
	X      int    `json:"x,omitempty"`      // source pixels
	Y      int    `json:"y,omitempty"`      //
	DX     int    `json:"dx,omitempty"`     // scroll
	DY     int    `json:"dy,omitempty"`     //
	Button int    `json:"button,omitempty"` // 1 left
	Key    string `json:"key,omitempty"`    // "Enter", "ctrl+s"
	Text   string `json:"text,omitempty"`   // typed run
	Title  string `json:"title,omitempty"`  // foreground window title
	// Start is when a run of typing began, when it differs from T: T is the
	// last keystroke, and a redaction that begins there leaves every frame of
	// the typing itself unblurred. Epoch milliseconds, like T.
	Start int64 `json:"start,omitempty"`
	// End is when the run of typing stopped, which is the last keystroke. T is
	// when it began and Start is the same moment kept for takes recorded before
	// the stamp was fixed. Without it a reader has to guess the run's length
	// from the next event, and a guess that comes up short leaves the tail of a
	// typed password unblurred and shows a guide two characters of a word.
	End  int64 `json:"end,omitempty"`
	Sens bool  `json:"sensitive,omitempty"`
	// SensWhy says which of the reasons made a run private, so a report can
	// say why a step has no text instead of leaving a person to guess:
	// "password" when a tree said the field holds private text, "no-control"
	// when neither tree named a control a person could have typed into, and the
	// text was withheld rather than risk it being a password.
	SensWhy string `json:"sensitive_because,omitempty"`
	// Field is the rectangle of the field the text went into: x,y,w,h in
	// capture pixels - the pixels of the frame that was captured, with (0,0) at
	// its top-left, before any zoom and before any scaling. It is not
	// window-relative and it is not screen-relative, and every reader of it has
	// to be told that in words, because a coordinate in the wrong space looks
	// exactly like one in the right space.
	Field []int `json:"field,omitempty"`
	// Name is what the control called itself in the accessibility tree when it
	// was clicked or typed into, and Rect is where it said it was: x,y,w,h in
	// capture pixels, the same space as Field above. The guide labels a step
	// with the control's own name rather than reading pixels, so a guide does
	// not depend on an optical reader being installed.
	// Drop marks an event that is not part of the task - a click in the
	// recorder's own window, which is the operator stopping the take rather
	// than a step in it. It is decided when the click happens, where the window
	// under the point is the real one, and applied when the take is cut.
	Drop bool `json:"drop,omitempty"`
	// Win is the top-level window the click went to, and WinTitle its title, both
	// read at the moment of the click. Asking the desktop at stop time answers
	// what is under that point then: a window that moved, a window that closed,
	// or a popup that has since gone all give the wrong answer, and a click on a
	// menu or the taskbar would decide what the whole take is cut to. The handle
	// is only meaningful to the process that recorded the take, which is where
	// the take is cut.
	Win      int64  `json:"win,omitempty"`
	WinTitle string `json:"win_title,omitempty"`
	// WinOwner is the window that owns the one the click landed in, read at the
	// same moment: a click on a menu item lands in the menu, which is gone by
	// stop time, and the owner is the application's frame that is still there.
	WinOwner int64  `json:"win_owner,omitempty"`
	WinPid   uint32 `json:"win_pid,omitempty"`
	// WinRect is the window's rectangle at the moment of the click, in screen
	// pixels. Comparing it with the rectangle at stop is how a window that moved
	// or was resized is found: a point-in-rectangle test misses a window dragged
	// thirty pixels, because the point is still inside it, and it fires on a
	// click that never was inside - a dropdown hanging below a combobox, a menu
	// near the edge of a small window - where nothing moved at all.
	WinRect []int `json:"win_rect,omitempty"`
	// WinOwnerRect is the owner's rectangle at the same moment. Each candidate is
	// compared against its own: a menu's rectangle and its owner's are never
	// equal, so comparing the owner against the menu's would call every menu
	// click a move and take the whole desktop for a perfectly good take.
	WinOwnerRect []int  `json:"win_owner_rect,omitempty"`
	Name         string `json:"name,omitempty"`
	Rect         []int  `json:"rect,omitempty"`
	// ID is the event's own identity inside one take. It is written to
	// events.jsonl, so rebuilding that take reads the same IDs back and an edit
	// keyed by ID still finds its event; a new recording of the same task is a
	// different take with its own IDs, and nothing carries over between them.
	//
	// It exists because the accessibility tree is asked on another thread: a
	// hook has milliseconds to return, so the answer arrives after the event
	// was written. A timestamp is shared by everything that happened in the
	// same millisecond, and two clicks that fast are a double click - exactly
	// the case a name must not be guessed at.
	ID int64 `json:"id,omitempty"`
}

// Take is take.json.
type Take struct {
	Name      string `json:"name"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	FPS       int    `json:"fps"`
	DurationM int64  `json:"duration_ms"`
	Start     int64  `json:"start_epoch_ms"`
	OS        string `json:"os"`
	Source    string `json:"source"` // how frames were captured
	// Crop is the region the capture was cut to, in the original capture's own
	// pixels, after the edge check moved it. It is written down because the
	// events, the guide's crops and the clip all have to agree about which
	// pixels the take is, and a correction that only the clip knows about is a
	// guide cropped four pixels away from its own video.
	Crop []int  `json:"crop,omitempty"`
	App  string `json:"app,omitempty"`
	// Stalls are the stretches where the capture returned the same frame over
	// and over, as [from, to] in milliseconds from the take's start. A capture
	// that stops seeing the screen change cannot be checked, and a clip made
	// from it shows a still where something happened - so the take says where
	// they were rather than leaving the still to be discovered in the video.
	Stalls [][2]int64 `json:"stalls_ms,omitempty"`
}

// LoadEvents reads events.jsonl and returns them sorted by time.
func LoadEvents(path string) ([]Event, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var evs []Event
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 1<<22)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var e Event
		if err := json.Unmarshal(line, &e); err != nil {
			continue // a truncated last line is not a reason to lose the take
		}
		if e.Type == "" || e.T == 0 {
			continue
		}
		evs = append(evs, e)
	}
	sort.Slice(evs, func(i, j int) bool { return evs[i].T < evs[j].T })
	return evs, sc.Err()
}

// SaveEvents writes events as jsonl.
func SaveEvents(path string, evs []Event) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	enc := json.NewEncoder(w)
	for _, e := range evs {
		if err := enc.Encode(e); err != nil {
			return err
		}
	}
	return w.Flush()
}

// Relative shifts every event to milliseconds from start, dropping anything
// outside the capture window.
func Relative(evs []Event, start int64, durMs int64) []Event {
	out := make([]Event, 0, len(evs))
	for _, e := range evs {
		t := e.T - start
		if t < 0 || (durMs > 0 && t > durMs+1500) {
			continue
		}
		e.T = t
		out = append(out, e)
	}
	return out
}

// EpochMs is a helper for recorders and drivers.
func EpochMs(t time.Time) int64 { return t.UnixNano() / int64(time.Millisecond) }

// Now is a helper for recorders and drivers.
func Now() int64 { return EpochMs(time.Now()) }
