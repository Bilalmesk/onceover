//go:build windows

// Package events records what the person did, from the operating system's own
// low-level hooks: every click with its position, every key, the scrolls, and
// which window had focus. This is the stream the camera and the guide are
// built from, so it has to be right even when the app being recorded swallows
// the input.
package events

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/Bilalmesk/onceover/internal/model"
	"github.com/Bilalmesk/onceover/internal/window"
)

var (
	user32 = syscall.NewLazyDLL("user32.dll")
	kernel = syscall.NewLazyDLL("kernel32.dll")

	procSetWindowsHookEx  = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHook = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHook      = user32.NewProc("CallNextHookEx")
	procGetMessage        = user32.NewProc("GetMessageW")
	procPostThreadMessage = user32.NewProc("PostThreadMessageW")
	procGetCurrentThread  = kernel.NewProc("GetCurrentThreadId")
	procGetForeground     = user32.NewProc("GetForegroundWindow")
	procGetWindowText     = user32.NewProc("GetWindowTextW")
	procToUnicode         = user32.NewProc("ToUnicode")
	procGetKeyState       = user32.NewProc("GetKeyState")
	procGetAsyncKeyState  = user32.NewProc("GetAsyncKeyState")
	procGetCursorPos      = user32.NewProc("GetCursorPos")
	procSetCursorPos      = user32.NewProc("SetCursorPos")
	procMouseEvent        = user32.NewProc("mouse_event")
	procKeybdEvent        = user32.NewProc("keybd_event")
	procSendInput         = user32.NewProc("SendInput")
	procGetSystemMetrics  = user32.NewProc("GetSystemMetrics")
)

const (
	whKeyboardLL = 13
	whMouseLL    = 14

	wmMousemove  = 0x0200
	wmLButtonDn  = 0x0201
	wmLButtonUp  = 0x0202
	wmRButtonDn  = 0x0204
	wmRButtonUp  = 0x0205
	wmMouseWheel = 0x020A
	wmKeyDown    = 0x0100
	wmKeyUp      = 0x0101
	wmSysKeyDown = 0x0104
	wmSysKeyUp   = 0x0105

	mouseEventLeftDown = 0x0002
	mouseEventLeftUp   = 0x0004
	keyEventKeyUp      = 0x0002
	vkShift            = 0x10
	typingIdleFlushMs  = 1200
	vkControl          = 0x11
	vkMenu             = 0x12
	vkS                = 0x53
	moveThrottleMs     = 16
	foregroundPollMs   = 400
)

type point struct{ X, Y int32 }

type msllHook struct {
	Pt        point
	MouseData uint32
	Flags     uint32
	Time      uint32
	ExtraInfo uintptr
}

type kbllHook struct {
	VkCode    uint32
	ScanCode  uint32
	Flags     uint32
	Time      uint32
	ExtraInfo uintptr
}

// Recorder collects events. Coordinates are converted into the capture's own
// space by subtracting the region origin, so a window-only capture still lines
// up with its frames.
type Recorder struct {
	mu        sync.Mutex
	ev        []model.Event
	originX   int
	originY   int
	typing    []rune
	typeAt    int64
	typeStart int64
	typeX     int
	typeY     int
	lastMove  int64
	lastWin   uintptr // the window the last focus event was about, by handle
	lastClick int64

	// Counters, not events: proof the callback fired even when a key could not
	// be turned into text.
	keysSeen  int64
	mouseSeen int64

	// nextID numbers the events in the take. typeID is the identity reserved
	// for the run of typing that is still being collected, and answers holds a
	// tree answer that arrived before its event existed.
	nextID      int64
	typeID      int64
	answers     map[int64]treeAnswer
	answered    map[int64]bool
	outstanding int64

	mouseHook uintptr
	keyHook   uintptr
	threadID  uint32
	started   bool
	stopOnce  sync.Once
	done      chan struct{}
	names     chan nameQuery

	// The stop key ends a recording from anywhere, because the app's own
	// window is out of the way while a task is being recorded: a person
	// cannot click Stop in a window that is not on screen.
	stopKey func()
	stopAsk chan struct{}
}

// nameQuery is an event waiting for the accessibility tree to say what it
// acted on. The hook itself must return in milliseconds, so the question is
// asked on another thread and the answer is written back onto the event, by
// the event's own ID.
type nameQuery struct {
	id   int64
	x, y int
	// field is a run of typing, which may not have been written yet, and focus
	// asks about the control with the keyboard focus rather than the one under
	// the pointer: text goes into the focused control, and the pointer can be
	// anywhere by the time the last character is typed.
	field bool
	focus bool
}

// treeAnswer is what the accessibility interfaces said about the control at a
// point.
type treeAnswer struct {
	name string
	rect [4]int
	// sens is the control holding text the operating system marks private:
	// a password box. It is the one fact in a take that must be acted on
	// rather than written down.
	sens bool
	// why is which of the reasons made the run private, so a report can say it.
	why string
}

var (
	activeMu sync.Mutex
	active   *Recorder
)

// Start installs the hooks. The caller gets a recorder that is already
// collecting; Stop must be called to unhook and read the events.
func Start(originX, originY int) (*Recorder, error) {
	r := &Recorder{originX: originX, originY: originY, done: make(chan struct{}),
		names: make(chan nameQuery, 64), stopAsk: make(chan struct{}, 1),
		answers: map[int64]treeAnswer{}, answered: map[int64]bool{}}
	ready := make(chan error, 1)
	go r.nameWorker()
	go r.stopWatcher()

	activeMu.Lock()
	active = r
	activeMu.Unlock()

	go func() {
		// A low-level hook needs a thread with a message loop, and the loop
		// has to stay on that thread.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		tid, _, _ := procGetCurrentThread.Call()
		r.threadID = uint32(tid)

		mouseCb := syscall.NewCallback(mouseProc)
		keyCb := syscall.NewCallback(keyProc)
		mh, _, err := procSetWindowsHookEx.Call(whMouseLL, mouseCb, 0, 0)
		if mh == 0 {
			ready <- fmt.Errorf("SetWindowsHookEx mouse: %v", err)
			return
		}
		kh, _, err := procSetWindowsHookEx.Call(whKeyboardLL, keyCb, 0, 0)
		if kh == 0 {
			procUnhookWindowsHook.Call(mh)
			ready <- fmt.Errorf("SetWindowsHookEx keyboard: %v", err)
			return
		}
		r.mouseHook, r.keyHook = mh, kh
		r.started = true
		ready <- nil

		var msg [48]byte // MSG is larger than we need; the loop only reads it
		for {
			ret, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&msg[0])), 0, 0, 0)
			if int32(ret) <= 0 {
				break
			}
		}
		procUnhookWindowsHook.Call(mh)
		procUnhookWindowsHook.Call(kh)
		close(r.done)
	}()

	if err := <-ready; err != nil {
		return nil, err
	}

	go r.pollForeground()
	go r.flushTypingLoop()
	return r, nil
}

// add writes an event and returns the identity it was given, so the tree's
// answer can be attached to it whenever it arrives.
func (r *Recorder) add(e model.Event) int64 {
	r.mu.Lock()
	if e.ID == 0 {
		e.ID = r.newIDLocked()
	}
	id := e.ID
	r.ev = append(r.ev, e)
	r.mu.Unlock()
	return id
}

func (r *Recorder) newIDLocked() int64 {
	r.nextID++
	return r.nextID
}

func (r *Recorder) flushTypingLoop() {
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-r.done:
			return
		case <-t.C:
			r.mu.Lock()
			idle := model.Now()-r.typeAt > typingIdleFlushMs
			if idle {
				r.flushTypingLocked()
			}
			r.mu.Unlock()
		}
	}
}

func (r *Recorder) flushTypingLocked() {
	if len(r.typing) == 0 {
		return
	}
	text := string(r.typing)
	r.typing = r.typing[:0]
	id := r.typeID
	r.typeID = 0
	// T is when the run began, which is when the step happened; typeAt is the
	// last keystroke and is only what the idle flush reads. The two were one
	// field, and the last keystroke won, so every type step sat the length of
	// its run - about 300 ms for twelve characters - after its own first key.
	e := model.Event{T: r.typeStart, Start: r.typeStart, End: r.typeAt, Type: "type", X: r.typeX, Y: r.typeY, Text: text, ID: id}
	if a, ok := r.answers[id]; ok {
		r.applyTreeAnswer(&e, a)
		r.answered[id] = true
		delete(r.answers, id)
	}
	r.ev = append(r.ev, e)
}

func (r *Recorder) pollForeground() {
	t := time.NewTicker(foregroundPollMs * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-r.done:
			return
		case <-t.C:
			h, _, _ := procGetForeground.Call()
			if h == 0 || window.IsOurWindow(h) {
				// This app's own window is never the window a task happened in.
				continue
			}
			var buf [512]uint16
			n, _, _ := procGetWindowText.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
			if n == 0 {
				continue
			}
			title := syscall.UTF16ToString(buf[:n])
			// A window is identified by its handle, not by its title. Comparing
			// titles meant that an application renaming itself mid-task - Notepad
			// adding the * that says the document is unsaved, after the first
			// character was typed - counted as a different window: the run was
			// flushed there and one step became two, "invoice" and " 4821".
			if title == "" || h == r.lastWin {
				continue
			}
			r.lastWin = h
			// A different window is a different field: the run of typing that
			// ended here is not the run that starts there.
			r.mu.Lock()
			r.flushTypingLocked()
			r.mu.Unlock()
			r.add(model.Event{T: model.Now(), Type: "focus", Title: title})
		}
	}
}

// Counts reports how many mouse and keyboard callbacks fired. This is the
// evidence that the hooks are delivering, separate from whether the keys could
// be decoded into text.
func (r *Recorder) Counts() (keys, mouse int64) {
	return atomic.LoadInt64(&r.keysSeen), atomic.LoadInt64(&r.mouseSeen)
}

// Snapshot copies the events collected so far.
func (r *Recorder) Snapshot() []model.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]model.Event, len(r.ev))
	copy(out, r.ev)
	return out
}

// Stop unhooks and returns everything recorded.
func (r *Recorder) Stop() []model.Event {
	r.stopOnce.Do(func() {
		r.mu.Lock()
		r.flushTypingLocked()
		r.mu.Unlock()
		// An answer still on its way belongs to this take: the last thing a
		// person typed is exactly the field the guide has to name, and a
		// recording stopped a moment after the typing would otherwise lose it.
		// The wait has to be at least as long as a question's own deadline, or a
		// run whose answer is still coming is written without it - and a run
		// written without an answer is a run whose text was kept.
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if atomic.LoadInt64(&r.outstanding) == 0 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if r.threadID != 0 {
			procPostThreadMessage.Call(uintptr(r.threadID), 0x0012 /* WM_QUIT */, 0, 0)
		}
		select {
		case <-r.done:
		case <-time.After(2 * time.Second):
		}
		// Fail closed on the last question: a typed run whose answer never came
		// is withheld, because the one thing that cannot be recovered is a
		// password written into a take.
		r.mu.Lock()
		for i := range r.ev {
			if r.ev[i].Type != "type" || r.ev[i].Sens || r.answered[r.ev[i].ID] {
				continue
			}
			r.ev[i].Sens = true
			r.ev[i].SensWhy = "no-answer"
			r.ev[i].Text = ""
		}
		r.mu.Unlock()
	})
	return r.Snapshot()
}

func mouseProc(nCode int32, wParam uintptr, lParam uintptr) uintptr {
	if nCode >= 0 && lParam != 0 {
		activeMu.Lock()
		r := active
		activeMu.Unlock()
		if r != nil {
			var ms *msllHook
			ms = (*msllHook)(unsafe.Pointer(lParam))
			x := int(ms.Pt.X) - r.originX
			y := int(ms.Pt.Y) - r.originY
			now := model.Now()
			atomic.AddInt64(&r.mouseSeen, 1)
			switch wParam {
			case wmMousemove:
				if now-r.lastMove >= moveThrottleMs {
					r.lastMove = now
					r.add(model.Event{T: now, Type: "move", X: x, Y: y})
				}
			case wmLButtonDn, wmRButtonDn:
				button := 1
				if wParam == wmRButtonDn {
					button = 2
				}
				// A click ends the run of typing before it. Without this, typing a
				// username, clicking the password box and typing again inside the
				// idle window makes one run named after the username field, with
				// the password's characters inside it - and the field that was
				// asked about is the wrong one, so nothing is withheld.
				r.mu.Lock()
				r.flushTypingLocked()
				r.mu.Unlock()
				r.lastClick = now
				// The window this click went to, read now rather than at stop
				// time: a popup that has closed, a window that moved or a click
				// on the taskbar all make the later question a different one.
				win := window.Root(window.WindowAt(int(ms.Pt.X), int(ms.Pt.Y)))
				owner := window.Owner(win)
				winTitle, winPid := "", uint32(0)
				var winRect, ownerRect []int
				if win != 0 {
					winTitle = window.TitleOf(win)
					winPid = window.PidOf(win)
					if r4, ok := window.RectOf(win); ok {
						winRect = []int{r4[0], r4[1], r4[2], r4[3]}
					}
				}
				if owner != 0 {
					if r4, ok := window.RectOf(owner); ok {
						ownerRect = []int{r4[0], r4[1], r4[2], r4[3]}
					}
				}
				id := r.add(model.Event{T: now, Type: "click", X: x, Y: y, Button: button,
					Win: int64(win), WinTitle: winTitle, WinOwner: int64(owner), WinPid: winPid,
					WinRect: winRect, WinOwnerRect: ownerRect})
				r.askName(id, int(ms.Pt.X), int(ms.Pt.Y))
			case wmMouseWheel:
				delta := int(int16(ms.MouseData >> 16))
				r.add(model.Event{T: now, Type: "scroll", X: x, Y: y, DY: delta / 120})
			}
		}
	}
	ret, _, _ := procCallNextHook.Call(0, uintptr(nCode), wParam, lParam)
	return ret
}

func keyProc(nCode int32, wParam uintptr, lParam uintptr) uintptr {
	if nCode >= 0 && lParam != 0 && (wParam == wmKeyDown || wParam == wmSysKeyDown) {
		activeMu.Lock()
		r := active
		activeMu.Unlock()
		if r != nil {
			atomic.AddInt64(&r.keysSeen, 1)
			kb := (*kbllHook)(unsafe.Pointer(lParam))
			now := model.Now()
			if kb.VkCode == vkS && held(vkControl) && held(vkMenu) {
				// The stop key is the operator's, not the task's: it ends the
				// recording and is not written into it as typing or a step.
				r.signalStop()
				ret, _, _ := procCallNextHook.Call(0, uintptr(nCode), wParam, lParam)
				return ret
			}
			ch, text := charFor(kb.VkCode, kb.ScanCode)
			if (!text || ch < 32) && !held(vkControl) && !held(vkMenu) {
				// No layout answer, or a control character: fall back to what the
				// key types. A chord is not text, so nothing is guessed while
				// Ctrl or Alt is down.
				ch, text = charForVK(kb.VkCode, held(vkShift))
			}
			if text && ch >= 32 {
				// The first character of a run is where the field is asked
				// about: the run is one event, so it is asked once, and the
				// answer has the whole run to arrive in.
				var askID int64
				var askX, askY int
				r.mu.Lock()
				if len(r.typing) == 0 {
					cx, cy := cursor()
					r.typeAt = now
					r.typeStart = now
					r.typeX, r.typeY = cx-r.originX, cy-r.originY
					r.typeID = r.newIDLocked()
					askID, askX, askY = r.typeID, cx, cy
				}
				r.typing = append(r.typing, ch)
				r.typeAt = now
				r.mu.Unlock()
				if askID != 0 {
					r.askField(askID, askX, askY)
				}
			} else if isModifier(kb.VkCode) {
				// A modifier on its own is not a step in a task.
			} else {
				name := keyName(kb.VkCode)
				if name == "" {
					// A key we cannot decode is still a key that happened, and
					// saying so is what makes a broken layout visible instead
					// of invisible.
					name = fmt.Sprintf("vk:%d", kb.VkCode)
				}
				if name != "" {
					r.mu.Lock()
					r.flushTypingLocked()
					r.mu.Unlock()
					cx, cy := cursor()
					r.add(model.Event{T: now, Type: "key", Key: name, X: cx - r.originX, Y: cy - r.originY})
				}
			}
		}
	}
	ret, _, _ := procCallNextHook.Call(0, uintptr(nCode), wParam, lParam)
	return ret
}

// held reports whether a key is down right now, which is how a combination is
// recognised from a hook that is told about one key at a time.
func held(vk uint32) bool {
	// GetAsyncKeyState, not GetKeyState: a hook thread is not the thread that
	// receives the keys, so its own key state can be stale.
	st, _, _ := procGetAsyncKeyState.Call(uintptr(vk))
	return int16(st) < 0
}

// SetStopKey names what to do when the person presses the stop combination.
// It is called from the recording, so the app can end a take without being on
// screen.
func (r *Recorder) SetStopKey(fn func()) {
	r.mu.Lock()
	r.stopKey = fn
	r.mu.Unlock()
}

func (r *Recorder) signalStop() {
	select {
	case r.stopAsk <- struct{}{}:
	default: // already asked for; one stop per press is enough
	}
}

// stopWatcher runs the stop action off the hook thread, which must return in
// milliseconds and must never wait for a recording to finish.
func (r *Recorder) stopWatcher() {
	for {
		select {
		case <-r.done:
			return
		case <-r.stopAsk:
			r.mu.Lock()
			fn := r.stopKey
			r.mu.Unlock()
			if fn != nil {
				fn()
			}
		}
	}
}

// StopKeyHint is what the app tells the person to press, and what the prove
// flow presses. One string, so the two cannot drift apart.
const StopKeyHint = "Ctrl+Alt+S"

// PressStopKey sends the stop combination through the same input path a person
// uses, so a test proves the key rather than a shortcut around it.
func PressStopKey() {
	procKeybdEvent.Call(vkControl, 0, 0, 0)
	procKeybdEvent.Call(vkMenu, 0, 0, 0)
	procKeybdEvent.Call(vkS, 0, 0, 0)
	time.Sleep(30 * time.Millisecond)
	procKeybdEvent.Call(vkS, 0, keyEventKeyUp, 0)
	procKeybdEvent.Call(vkMenu, 0, keyEventKeyUp, 0)
	procKeybdEvent.Call(vkControl, 0, keyEventKeyUp, 0)
}

func cursor() (int, int) {
	var p point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	return int(p.X), int(p.Y)
}

// charFor turns a key press into the character it produces, using the keyboard
// layout the person is actually on.
func charFor(vk, scan uint32) (rune, bool) {
	var state [256]byte
	if shift, _, _ := procGetKeyState.Call(vkShift); int16(shift) < 0 {
		state[vkShift] = 0x80
	}
	var buf [8]uint16
	n, _, _ := procToUnicode.Call(uintptr(vk), uintptr(scan),
		uintptr(unsafe.Pointer(&state[0])), uintptr(unsafe.Pointer(&buf[0])), 0)
	if int32(n) == 1 {
		return rune(buf[0]), true
	}
	return 0, false
}

func isModifier(vk uint32) bool {
	switch vk {
	case vkControl, vkMenu, 0x10 /* shift */, 0x5B /* lwin */, 0x5C /* rwin */ :
		return true
	}
	return false
}

func keyName(vk uint32) string {
	switch vk {
	case 0x0D:
		return "Enter"
	case 0x09:
		return "Tab"
	case 0x1B:
		return "Escape"
	case 0x08:
		return "Backspace"
	case 0x25:
		return "Left"
	case 0x26:
		return "Up"
	case 0x27:
		return "Right"
	case 0x28:
		return "Down"
	case 0x2E:
		return "Delete"
	}
	return ""
}

// SyntheticClick moves the pointer and clicks, for the self-test. It goes
// through the same input path a person does, so the hooks see it exactly as
// they would see a real click.
func SyntheticClick(x, y int) {
	procSetCursorPos.Call(uintptr(x), uintptr(y))
	time.Sleep(20 * time.Millisecond)
	procMouseEvent.Call(mouseEventLeftDown, 0, 0, 0, 0)
	time.Sleep(30 * time.Millisecond)
	procMouseEvent.Call(mouseEventLeftUp, 0, 0, 0, 0)
}

// mouseInput is MOUSEINPUT, and mouseEvent is INPUT with a mouse union: the
// same forty bytes SendInput expects on a 64-bit build.
type mouseInput struct {
	Dx    int32
	Dy    int32
	Data  uint32
	Flags uint32
	Time  uint32
	_     uint32
	Extra uintptr
}

type mouseEvent struct {
	Type uint32
	_    uint32
	Mi   mouseInput
}

// ClickScreen clicks at a screen point the way a person does: the pointer
// moves there and the button goes down and up through SendInput, with absolute
// coordinates. Posting messages at a window is a different thing, and it needs
// the window that should receive them; this needs only the point on the glass.
func ClickScreen(x, y int) {
	const (
		inputMouse   = 0
		moveAbsolute = 0x0001 | 0x8000
		leftDown     = 0x0002
		leftUp       = 0x0004
		smCXScreen   = 0
		smCYScreen   = 1
	)
	sw, _, _ := procGetSystemMetrics.Call(smCXScreen)
	sh, _, _ := procGetSystemMetrics.Call(smCYScreen)
	nx, ny := 0, 0
	if int(sw) > 1 {
		nx = int(float64(x) * 65535 / float64(int(sw)-1))
	}
	if int(sh) > 1 {
		ny = int(float64(y) * 65535 / float64(int(sh)-1))
	}
	// The pointer is put on the point first, so the window under it is the one
	// the system would give a real click to, and given a moment to settle.
	procSetCursorPos.Call(uintptr(x), uintptr(y))
	time.Sleep(80 * time.Millisecond)

	var ev [3]mouseEvent
	ev[0].Type = inputMouse
	ev[0].Mi.Dx, ev[0].Mi.Dy, ev[0].Mi.Flags = int32(nx), int32(ny), moveAbsolute
	ev[1].Type = inputMouse
	ev[1].Mi.Flags = leftDown
	ev[2].Type = inputMouse
	ev[2].Mi.Flags = leftUp
	size := unsafe.Sizeof(ev[0])
	if n, _, _ := procSendInput.Call(3, uintptr(unsafe.Pointer(&ev[0])), size); n == 3 {
		time.Sleep(30 * time.Millisecond)
		return
	}
	// keybd_event's cousin: the oldest path there is, still there when the
	// newer one refuses.
	procMouseEvent.Call(mouseEventLeftDown, 0, 0, 0, 0)
	time.Sleep(30 * time.Millisecond)
	procMouseEvent.Call(mouseEventLeftUp, 0, 0, 0, 0)
	time.Sleep(30 * time.Millisecond)
}

// MovePointer puts the pointer somewhere without clicking. It exists so a proof
// can move the pointer away from a field after clicking into it, and show that
// the field was named by the keyboard focus rather than by where the pointer
// happened to be.
func MovePointer(x, y int) {
	procSetCursorPos.Call(uintptr(x), uintptr(y))
	time.Sleep(30 * time.Millisecond)
}

// SyntheticType sends a printable character through the real input path, using
// SendInput, which is what a person's keyboard actually produces. keybd_event
// stays as a fallback because it is the one API that has never been removed.
func SyntheticType(vk uint32) {
	if sendKey(vk) {
		return
	}
	procKeybdEvent.Call(uintptr(vk), 0, 0, 0)
	time.Sleep(25 * time.Millisecond)
	procKeybdEvent.Call(uintptr(vk), 0, keyEventKeyUp, 0)
}

type keybdInput struct {
	Vk    uint16
	Scan  uint16
	Flags uint32
	Time  uint32
	Extra uintptr
}

type input struct {
	Type uint32
	_    uint32 // padding to the union's alignment
	Ki   keybdInput
	_    [8]byte
}

// sendKey injects one key press and release with SendInput.
func sendKey(vk uint32) bool {
	const (
		inputKeyboard = 1
		keyUp         = 0x0002
	)
	var in [2]input
	in[0].Type = inputKeyboard
	in[0].Ki.Vk = uint16(vk)
	in[1].Type = inputKeyboard
	in[1].Ki.Vk = uint16(vk)
	in[1].Ki.Flags = keyUp
	size := unsafe.Sizeof(in[0])
	n, _, _ := procSendInput.Call(2, uintptr(unsafe.Pointer(&in[0])), size)
	return n == 2
}

// Describe renders the stream for a log line.
func Describe(ev []model.Event) string {
	var b strings.Builder
	for _, e := range ev {
		if e.Type == "move" {
			continue
		}
		fmt.Fprintf(&b, "%s(%d,%d) ", e.Type, e.X, e.Y)
	}
	return strings.TrimSpace(b.String())
}

// askName queues an event for the accessibility tree. It never blocks: the
// hook is on a thread with a deadline, and a slow answer is worth less than a
// hook that keeps working.
func (r *Recorder) askName(id int64, x, y int) {
	r.enqueue(nameQuery{id: id, x: x, y: y})
}

// askField asks about the control the text is going into: the focused one when
// the tree can name it, and the one under the pointer when it cannot.
func (r *Recorder) askField(id int64, x, y int) {
	r.enqueue(nameQuery{id: id, x: x, y: y, field: true, focus: true})
}

func (r *Recorder) enqueue(q nameQuery) {
	if r.names == nil || q.id == 0 {
		return
	}
	atomic.AddInt64(&r.outstanding, 1)
	select {
	case r.names <- q:
	default:
		// The queue is full: an answer nobody is waiting for is worth less than
		// a queue that never blocks the hook.
		atomic.AddInt64(&r.outstanding, -1)
	}
}

// nameWorker answers those questions and writes the answer onto the event.
func (r *Recorder) nameWorker() {
	window.InitCOMForAccessibility()
	for {
		select {
		case <-r.done:
			// Anything already queued was asked before the take ended, so it is
			// answered before the worker stops rather than thrown away.
			for {
				select {
				case q := <-r.names:
					r.answer(q)
				default:
					return
				}
			}
		case q := <-r.names:
			r.answer(q)
		}
	}
}

// answer asks the tree and attaches what it said to the event that asked.
func (r *Recorder) answer(q nameQuery) {
	defer atomic.AddInt64(&r.outstanding, -1)

	// Two and a half seconds: long enough for a cold UI Automation call into a
	// browser, short enough that a provider that never answers cannot hold up
	// the rest of the take.
	//
	// A tree that does not answer must not stop the next question being asked:
	// one call that never returns would leave every later step unnamed for the
	// rest of the take. So the question has a deadline, and a question that
	// misses it is answered with nothing rather than with a guess.
	ans, _, ours := askTree(q)

	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.ev) - 1; i >= 0; i-- {
		if r.ev[i].ID != q.id {
			continue
		}
		r.answered[q.id] = true
		if ours {
			r.ev[i].Drop = true
		} else {
			r.applyTreeAnswer(&r.ev[i], ans)
		}
		return
	}
	if q.field {
		// The run of typing has not been written yet: the answer waits for it.
		r.answers[q.id] = ans
	}
}

// askTree asks the interfaces about an event, with a deadline. A click in this
// app's own window is the operator stopping the recording, not part of the
// task, and that is decided here, where the window under the point is the real
// one.
func askTree(q nameQuery) (ans treeAnswer, named, ours bool) {
	type result struct {
		ans   treeAnswer
		named bool
		ours  bool
	}
	done := make(chan result, 1)
	go func() {
		ours := window.IsOurWindowAt(q.x, q.y)
		var a treeAnswer
		named := false
		if q.focus {
			if c, ok := window.Focused(); ok {
				a = treeAnswer{name: c.Name, rect: c.Rect, sens: c.Password}
				if a.sens {
					a.why = "password"
				}
				named = c.IsTextField()
				// The two trees report "private" in different ways and either
				// one may be the only one that has it: a password box drawn by
				// a browser's renderer can be IsPassword to UI Automation and
				// nothing special to the older tree. So the second tree is asked
				// about the same control - the centre of the rectangle it just
				// named, not the pointer, which may be somewhere else entirely.
				if c.Rect != [4]int{} {
					at := window.Inspect(c.Rect[0]+c.Rect[2]/2, c.Rect[1]+c.Rect[3]/2)
					if !a.sens && at.Password {
						a.sens = true
						a.why = "password"
					}
					if a.name == "" {
						a.name = at.Name
					}
					if a.rect == [4]int{} {
						a.rect = at.Rect
					}
					named = named || at.IsTextField()
				}
			}
		}
		if a.name == "" && a.rect == [4]int{} && !a.sens {
			c := window.Inspect(q.x, q.y)
			a = treeAnswer{name: c.Name, rect: c.Rect, sens: c.Password}
			if a.sens {
				a.why = "password"
			}
			named = named || c.IsTextField()
		}
		if q.field && !a.sens && !named {
			// Neither tree named a control a person could have typed into. What
			// they typed is not recorded, because the one case this cannot
			// afford to get wrong is a field that had not been named yet - a
			// page whose accessibility tree is still coming up looks exactly
			// like this.
			a.sens = true
			a.why = "no-control"
		}
		done <- result{ans: a, named: named, ours: ours}
	}()
	select {
	case r := <-done:
		return r.ans, r.named, r.ours
	case <-time.After(2500 * time.Millisecond):
		// No answer in time. A typed run is withheld on a missing answer, which
		// is the safe side; a click simply goes unnamed. The reason is its own
		// - "timeout", not "no-control" - because a slow tree and a canvas app
		// produce the same missing label and only one of them is worth raising
		// the deadline for.
		if q.field {
			return treeAnswer{sens: true, why: "timeout"}, false, false
		}
		return treeAnswer{}, false, false
	}
}

// applyTreeAnswer writes what the trees said onto an event. Rect is moved into
// the capture's own space, and a typed run gets the control as its field: that
// rectangle is where the text went, which is what the guide names and what the
// redactor hides.
//
// A field the operating system marks private is marked on the event and its
// text is dropped here, at the moment the answer arrives. Blurring the pixels
// is the renderer's job; not keeping the password in the take file is this
// one's, and a take file is a thing people copy around.
func (r *Recorder) applyTreeAnswer(e *model.Event, a treeAnswer) {
	if a.name != "" {
		e.Name = a.name
	}
	if a.rect != [4]int{} {
		e.Rect = []int{a.rect[0] - r.originX, a.rect[1] - r.originY, a.rect[2], a.rect[3]}
		if e.Type == "type" {
			e.Field = e.Rect
		}
	}
	if a.sens && e.Type == "type" {
		e.Sens = true
		e.SensWhy = a.why
		e.Text = ""
	}
}
