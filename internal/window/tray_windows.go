//go:build windows

package window

import (
	"fmt"
	"syscall"
	"unsafe"
)

// A recording must never be stoppable only by memory.
//
// While a task is being recorded this app's window is minimised, which leaves
// nothing on screen but the task itself. The notification area is the one place
// that is always there: an icon goes into it when a take starts, says the key
// when it appears, keeps the key in its tooltip for as long as the recording
// lasts, and offers Stop on its own menu. The chord is then a convenience
// rather than the only way out.

const (
	nimAdd    = 0x00000000
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004
	nifInfo    = 0x00000010

	niifInfo = 0x00000001

	// wmTray is where the icon sends what was done to it.
	wmTray = 0x8000 + 5

	trayID = 1

	wmTrayLeftUp   = 0x0202
	wmTrayLeftDbl  = 0x0203
	wmTrayRightUp  = 0x0205
	menuStop       = 1
	menuShow       = 2
	tpmRightButton = 0x0002
	tpmReturnCmd   = 0x0100
	tpmNonotify    = 0x0080
)

var (
	shell32             = syscall.NewLazyDLL("shell32.dll")
	procShellNotifyIcon = shell32.NewProc("Shell_NotifyIconW")
	procCreatePopupMenu = user32.NewProc("CreatePopupMenu")
	procAppendMenu      = user32.NewProc("AppendMenuW")
	procTrackPopupMenu  = user32.NewProc("TrackPopupMenu")
	procDestroyMenu     = user32.NewProc("DestroyMenu")

	trayStop func()
	trayOn   bool
)

// notifyIconData is NOTIFYICONDATAW, field for field and padding for padding:
// Shell_NotifyIcon refuses a structure whose cbSize it does not recognise, and
// a wrong size looks exactly like a tray that does not work.
type notifyIconData struct {
	CbSize           uint32
	_                uint32
	HWnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	_                uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         [16]byte
	HBalloonIcon     uintptr
}

// ShowTrayNotice puts the recording icon in the notification area and says how
// to stop. onStop is what the icon's menu runs.
func ShowTrayNotice(hint string, onStop func()) {
	if hwnd == 0 {
		fmt.Println("tray: no window yet, so no recording notice")
		return
	}
	trayStop = onStop
	var nid notifyIconData
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.HWnd = hwnd
	nid.UID = trayID
	nid.UFlags = nifMessage | nifIcon | nifTip | nifInfo
	nid.UCallbackMessage = wmTray
	icon, _, _ := procLoadIcon.Call(0, 32512 /* IDI_APPLICATION */)
	nid.HIcon = icon
	setString(nid.SzTip[:], "Onceover is recording. "+hint+" stops it.")
	setString(nid.SzInfoTitle[:], "Recording")
	setString(nid.SzInfo[:], "Press "+hint+" to stop, or right-click this icon.")
	nid.DwInfoFlags = niifInfo
	if r, _, err := procShellNotifyIcon.Call(nimAdd, uintptr(unsafe.Pointer(&nid))); r == 0 {
		// A tray that will not take the icon is worth a line in the log, not a
		// reason to lose the recording: the stop key still works.
		fmt.Printf("tray: Shell_NotifyIcon failed: %v\n", err)
		return
	}
	trayOn = true
	fmt.Printf("tray: recording notice shown, %s stops it\n", hint)
}

// HideTrayNotice removes the icon when the recording ends.
func HideTrayNotice() {
	if hwnd == 0 || !trayOn {
		return
	}
	var nid notifyIconData
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.HWnd = hwnd
	nid.UID = trayID
	procShellNotifyIcon.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
	trayOn = false
	trayStop = nil
}

// trayClicked handles what was done to the icon: a double-click brings the
// window back, a right-click offers the two things a person might want.
func trayClicked(lparam uintptr) {
	switch uint32(lparam) & 0xFFFF {
	case wmTrayLeftDbl:
		ComeBack()
	case wmTrayRightUp:
		trayMenu()
	}
}

func trayMenu() {
	hmenu, _, _ := procCreatePopupMenu.Call()
	if hmenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hmenu)
	appendMenu(hmenu, menuStop, "Stop recording")
	appendMenu(hmenu, menuShow, "Show Onceover")
	// The menu only closes properly when the window that owns it is foreground.
	procSetForeground.Call(hwnd)
	var p struct{ X, Y int32 }
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	cmd, _, _ := procTrackPopupMenu.Call(hmenu,
		tpmRightButton|tpmReturnCmd|tpmNonotify,
		uintptr(p.X), uintptr(p.Y), 0, hwnd, 0)
	switch cmd {
	case menuStop:
		if trayStop != nil {
			// Off the window's thread: stopping a recording waits for the
			// encoder, and a message loop that waits is a frozen window.
			go trayStop()
		}
	case menuShow:
		ComeBack()
	}
	procPostMessage.Call(hwnd, 0 /* WM_NULL */, 0, 0)
}

func appendMenu(hmenu uintptr, id int, text string) {
	procAppendMenu.Call(hmenu, 0x0000 /* MF_STRING */, uintptr(id), uintptr(unsafe.Pointer(utf16z(text))))
}

// utf16z is a NUL-terminated copy of s for the Windows menu API, which keeps
// the pointer for the call rather than the rest of the process's life.
func utf16z(s string) *uint16 {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		return nil
	}
	return p
}

// setString writes a Go string into a fixed-size Windows character array,
// leaving the terminator in place.
func setString(dst []uint16, s string) {
	src, err := syscall.UTF16FromString(s)
	if err != nil || len(src) == 0 {
		return
	}
	if len(src) > len(dst) {
		src = src[:len(dst)]
		src[len(src)-1] = 0
	}
	copy(dst, src)
}
