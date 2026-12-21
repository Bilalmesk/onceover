//go:build windows

package capture

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	"github.com/Bilalmesk/onceover/internal/window"
)

// Windows capture: BitBlt from the screen device context into a top-down DIB,
// one frame at a time. No cgo, no driver, no external capture service; the
// same frames the desktop is showing, cursor excluded because the renderer
// draws its own.

var (
	user32 = syscall.NewLazyDLL("user32.dll")
	gdi32  = syscall.NewLazyDLL("gdi32.dll")

	procGetDC                  = user32.NewProc("GetDC")
	procReleaseDC              = user32.NewProc("ReleaseDC")
	procGetSystemMetrics       = user32.NewProc("GetSystemMetrics")
	procSetProcessDPIAware     = user32.NewProc("SetProcessDPIAware")
	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procBitBlt                 = gdi32.NewProc("BitBlt")
	procGetDIBits              = gdi32.NewProc("GetDIBits")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procDeleteDC               = gdi32.NewProc("DeleteDC")
	procPrintWindow            = user32.NewProc("PrintWindow")
	procGetForegroundWindow    = user32.NewProc("GetForegroundWindow")
)

const (
	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCxVirtualScreen = 78
	smCyVirtualScreen = 79

	srcCopy    = 0x00CC0020
	captureBlt = 0x40000000
	dibRGB     = 0
	biRGB      = 0

	// PW_RENDERFULLCONTENT asks the window to draw itself including whatever it
	// hands to the compositor. Without it a window that draws through DWM
	// answers with an empty or stale bitmap.
	pwRenderFullContent = 2
)

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type bitmapInfo struct {
	Header bitmapInfoHeader
	Colors [1]uint32
}

// GDOptions describe a Windows capture.
type GDOptions struct {
	Dir     string
	FPS     int
	Seconds float64
	Name    string
	// Region, when non-zero, captures only that rectangle of the virtual
	// desktop instead of the whole thing.
	Region [4]int
}

type screenGrabber struct {
	originX   int
	originY   int
	hdcScreen syscall.Handle
	hdcMem    syscall.Handle
	hBitmap   syscall.Handle
	old       uintptr
	info      bitmapInfo
	w, h      int
	buf       []byte
}

func openGrabber(region [4]int) (*screenGrabber, error) {
	// Physical pixels, so the capture matches what the person sees on a
	// scaled display. The accessibility tree answers in the same space - screen
	// pixels - and that is only true while this process is DPI aware, so the
	// answer is checked rather than assumed: an unaware process would be handed
	// scaled rectangles for a frame that is not scaled, and every control would
	// be placed plausibly and wrong.
	_, _, _ = procSetProcessDPIAware.Call()
	if a, dpi, err := window.DPIAt(0, 0); err == nil {
		if a == window.AwarenessUnaware {
			return nil, fmt.Errorf("this process is not DPI aware (%s, monitor %d dpi): control rectangles and captured pixels would be in different spaces", a, dpi)
		}
	}

	x, y := region[0], region[1]
	w, h := region[2], region[3]
	if w <= 0 || h <= 0 {
		vx, _, _ := procGetSystemMetrics.Call(smXVirtualScreen)
		vy, _, _ := procGetSystemMetrics.Call(smYVirtualScreen)
		vw, _, _ := procGetSystemMetrics.Call(smCxVirtualScreen)
		vh, _, _ := procGetSystemMetrics.Call(smCyVirtualScreen)
		x, y, w, h = int(int32(vx)), int(int32(vy)), int(int32(vw)), int(int32(vh))
	}
	if w <= 0 || h <= 0 {
		return nil, errors.New("screen reports no size")
	}

	hdcScreen, _, err := procGetDC.Call(0)
	if hdcScreen == 0 {
		return nil, fmt.Errorf("GetDC: %v", err)
	}
	hdcMem, _, err := procCreateCompatibleDC.Call(hdcScreen)
	if hdcMem == 0 {
		return nil, fmt.Errorf("CreateCompatibleDC: %v", err)
	}
	hBitmap, _, err := procCreateCompatibleBitmap.Call(hdcScreen, uintptr(w), uintptr(h))
	if hBitmap == 0 {
		return nil, fmt.Errorf("CreateCompatibleBitmap: %v", err)
	}
	old, _, _ := procSelectObject.Call(hdcMem, hBitmap)

	g := &screenGrabber{
		hdcScreen: syscall.Handle(hdcScreen),
		hdcMem:    syscall.Handle(hdcMem),
		hBitmap:   syscall.Handle(hBitmap),
		old:       old,
		w:         w,
		h:         h,
		buf:       make([]byte, w*h*4),
	}
	g.info.Header = bitmapInfoHeader{
		Size:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		Width:       int32(w),
		Height:      -int32(h), // top-down
		Planes:      1,
		BitCount:    32,
		Compression: biRGB,
		SizeImage:   uint32(w * h * 4),
	}
	g.originX, g.originY = x, y
	return g, nil
}

// origin is the top-left of the captured region in virtual desktop coordinates.
func (g *screenGrabber) origin() (int, int) { return g.originX, g.originY }

// Grab fills the frame buffer with the current screen as BGRA.
func (g *screenGrabber) Grab() ([]byte, error) {
	ok, _, err := procBitBlt.Call(uintptr(g.hdcMem), 0, 0, uintptr(g.w), uintptr(g.h),
		uintptr(g.hdcScreen), uintptr(g.originX), uintptr(g.originY), srcCopy|captureBlt)
	if ok == 0 {
		return nil, fmt.Errorf("BitBlt: %v", err)
	}
	got, _, err := procGetDIBits.Call(uintptr(g.hdcMem), uintptr(g.hBitmap), 0, uintptr(g.h),
		uintptr(unsafe.Pointer(&g.buf[0])), uintptr(unsafe.Pointer(&g.info)), dibRGB)
	if got == 0 {
		return nil, fmt.Errorf("GetDIBits: %v", err)
	}
	return g.buf, nil
}

// Foreground is the window the person is working in, which is the one worth
// asking when the screen stops answering.
func Foreground() uintptr {
	h, _, _ := procGetForegroundWindow.Call()
	return h
}

// Refresh asks a window to draw itself into the frame we already have.
//
// A screen BitBlt reads the composited surface, and on a session with no
// visible desktop - or a window that has stopped being composited - that
// surface stops changing while the application is still working. PrintWindow
// goes to the application instead: it sends WM_PRINT with PW_RENDERFULLCONTENT
// and the window draws itself into a bitmap of our own. The bitmap is then put
// into the frame at the window's place on screen, so the frame is the screen
// with that window refreshed in it.
//
// It returns false when the window would not draw, which is information: the
// caller keeps the screen's frame and the take records the stall.
func (g *screenGrabber) Refresh(h uintptr) bool {
	if h == 0 {
		return false
	}
	r, ok := window.RectOf(h)
	if !ok || r[2] <= 0 || r[3] <= 0 {
		return false
	}
	x, y, w, hh := r[0]-g.originX, r[1]-g.originY, r[2], r[3]
	sx, sy := 0, 0
	if x < 0 {
		sx, w, x = -x, w+x, 0
	}
	if y < 0 {
		sy, hh, y = -y, hh+y, 0
	}
	if w <= 0 || hh <= 0 {
		return false
	}
	if x+w > g.w {
		w = g.w - x
	}
	if y+hh > g.h {
		hh = g.h - y
	}
	if w <= 0 || hh <= 0 {
		return false
	}
	hdcWin, _, _ := procCreateCompatibleDC.Call(uintptr(g.hdcScreen))
	if hdcWin == 0 {
		return false
	}
	defer procDeleteDC.Call(hdcWin)
	bmp, _, _ := procCreateCompatibleBitmap.Call(uintptr(g.hdcScreen), uintptr(r[2]), uintptr(r[3]))
	if bmp == 0 {
		return false
	}
	defer procDeleteObject.Call(bmp)
	old, _, _ := procSelectObject.Call(hdcWin, bmp)
	defer procSelectObject.Call(hdcWin, old)
	if drawn, _, _ := procPrintWindow.Call(h, hdcWin, pwRenderFullContent); drawn == 0 {
		return false
	}
	if ok, _, _ := procBitBlt.Call(uintptr(g.hdcMem), uintptr(x), uintptr(y), uintptr(w), uintptr(hh),
		hdcWin, uintptr(sx), uintptr(sy), srcCopy); ok == 0 {
		return false
	}
	got, _, _ := procGetDIBits.Call(uintptr(g.hdcMem), uintptr(g.hBitmap), 0, uintptr(g.h),
		uintptr(unsafe.Pointer(&g.buf[0])), uintptr(unsafe.Pointer(&g.info)), dibRGB)
	return got != 0
}

// Size reports the capture size.
func (g *screenGrabber) Size() (int, int) { return g.w, g.h }

// Close releases the GDI objects.
func (g *screenGrabber) Close() {
	procSelectObject.Call(uintptr(g.hdcMem), g.old)
	procDeleteObject.Call(uintptr(g.hBitmap))
	procDeleteDC.Call(uintptr(g.hdcMem))
	procReleaseDC.Call(0, uintptr(g.hdcScreen))
}

// encodeRaw turns the captured BGRA frames into source.mp4.
func encodeRaw(rawPath, out string, w, h, fps int) error {
	ff, err := ffmpegPath()
	if err != nil {
		return err
	}
	cmd := exec.Command(ff, "-y", "-v", "error",
		"-f", "rawvideo", "-pix_fmt", "bgra",
		"-s", fmt.Sprintf("%dx%d", w, h),
		"-r", fmt.Sprint(fps), "-i", rawPath,
		"-an", "-c:v", "libx264", "-preset", "veryfast", "-crf", "14",
		"-pix_fmt", "yuv420p", out)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("encode source: %w", err)
	}
	return nil
}

// FFmpeg reports the ffmpeg the build will use.
func FFmpeg() (string, error) { return ffmpegPath() }

// ffmpegPath finds ffmpeg: beside the executable first, so a shipped copy is
// always preferred over whatever happens to be installed.
func ffmpegPath() (string, error) {
	if exe, err := os.Executable(); err == nil {
		p := filepath.Join(filepath.Dir(exe), "ffmpeg.exe")
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		return p, nil
	}
	if p, err := exec.LookPath("ffmpeg.exe"); err == nil {
		return p, nil
	}
	return "", errors.New("ffmpeg not found: put ffmpeg.exe next to onceover.exe or on PATH")
}
