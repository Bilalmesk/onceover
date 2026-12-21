//go:build windows

package window

import (
	"fmt"
	"syscall"
	"unsafe"
)

// DPI, and why it decides whether a rectangle means anything at all.
//
// A control's rectangle comes from the application that owns it, in screen
// pixels. A captured frame is the desktop's own pixels. Those are the same
// space only while this process is DPI aware: an unaware process is handed
// scaled coordinates for everything it asks about, while its capture is not
// scaled, so every rectangle lands somewhere plausible and wrong - which is the
// worst kind of wrong, because nothing about it looks broken.
//
// MakeDPIAware is called before any window exists, which is the only moment the
// answer can be chosen. DPIAt reports what the process actually got, so a run
// can show it instead of assuming it.

var (
	shcore               = syscall.NewLazyDLL("shcore.dll")
	procGetProcessDPI    = shcore.NewProc("GetProcessDpiAwareness")
	procGetDpiForMonitor = shcore.NewProc("GetDpiForMonitor")
	procMonitorFromPoint = user32.NewProc("MonitorFromPoint")
)

// Awareness is what Windows says this process is.
type Awareness int

const (
	AwarenessUnaware    Awareness = 0
	AwarenessSystem     Awareness = 1
	AwarenessPerMonitor Awareness = 2
)

func (a Awareness) String() string {
	switch a {
	case AwarenessUnaware:
		return "unaware"
	case AwarenessSystem:
		return "system"
	case AwarenessPerMonitor:
		return "per-monitor"
	}
	return fmt.Sprintf("unknown(%d)", int(a))
}

// DPIAt reports the process's DPI awareness and the effective DPI of the
// monitor at a point. The DPI is what the monitor is drawing at, which is the
// number a reader needs to know when a rectangle and a frame are compared.
func DPIAt(x, y int) (Awareness, int, error) {
	var awareness int32
	hr, _, _ := procGetProcessDPI.Call(0, uintptr(unsafe.Pointer(&awareness)))
	if int32(hr) < 0 {
		return -1, 0, fmt.Errorf("GetProcessDpiAwareness: 0x%08x", uint32(hr))
	}
	pt := uintptr(uint64(uint32(x)) | uint64(uint32(y))<<32)
	hmon, _, _ := procMonitorFromPoint.Call(pt, 2 /* MONITOR_DEFAULTTONEAREST */)
	if hmon == 0 {
		return Awareness(awareness), 0, fmt.Errorf("MonitorFromPoint found no monitor at %d,%d", x, y)
	}
	var dx, dy uint32
	hr, _, _ = procGetDpiForMonitor.Call(hmon, 0, /* MDT_EFFECTIVE_DPI */
		uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy)))
	if int32(hr) < 0 {
		return Awareness(awareness), 0, fmt.Errorf("GetDpiForMonitor: 0x%08x", uint32(hr))
	}
	return Awareness(awareness), int(dx), nil
}
