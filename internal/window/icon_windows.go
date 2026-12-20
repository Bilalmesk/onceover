//go:build windows

package window

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"unsafe"

	xdraw "golang.org/x/image/draw"

	"github.com/Bilalmesk/onceover/internal/icon"
)

// The window, the taskbar button and the notification area all show this app
// rather than the generic Windows mark. The drawing lives in internal/icon as a
// PNG, which is what the page uses too; here it is turned into the HICON the
// shell wants, at the two sizes the shell asks for.

var (
	procSendMessage       = user32.NewProc("SendMessageW")
	procCreateIconFromRes = user32.NewProc("CreateIconFromResourceEx")

	iconBig   uintptr
	iconSmall uintptr
)

const (
	wmSetIcon   = 0x0080
	iconSmallID = 0
	iconBigID   = 1
)

// installIcon draws the app's icon at the sizes Windows uses and puts it on the
// window. It is called once the window exists; the handles are kept for the
// life of the process, because the shell holds them.
func installIcon() {
	iconBig = iconFromPNG(icon.PNG(), 32)
	iconSmall = iconFromPNG(icon.PNG(), 16)
	if hwnd == 0 {
		return
	}
	if iconBig != 0 {
		procSendMessage.Call(hwnd, wmSetIcon, iconBigID, iconBig)
	}
	if iconSmall != 0 {
		procSendMessage.Call(hwnd, wmSetIcon, iconSmallID, iconSmall)
	}
	if iconBig == 0 && iconSmall == 0 {
		println("icon: could not draw the app's icon; the window keeps the default")
	}
}

// trayIcon is what the notification area shows: the larger drawing, which the
// shell scales for the display's DPI.
func trayIcon() uintptr {
	if iconBig != 0 {
		return iconBig
	}
	if iconSmall != 0 {
		return iconSmall
	}
	h, _, _ := procLoadIcon.Call(0, 32512 /* IDI_APPLICATION */)
	return h
}

// iconFromPNG scales the drawing to one size and hands it to Windows in the
// form an icon resource has: a bitmap header, the colours bottom-up, then the
// mask. CreateIconFromResourceEx is the call that takes exactly that.
func iconFromPNG(data []byte, size int) uintptr {
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return 0
	}
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), xdraw.Over, nil)

	maskRow := ((size + 31) / 32) * 4
	total := 40 + size*size*4 + maskRow*size
	buf := make([]byte, total)
	le := binary.LittleEndian
	le.PutUint32(buf[0:], 40)                   // biSize
	le.PutUint32(buf[4:], uint32(size))         // biWidth
	le.PutUint32(buf[8:], uint32(size*2))       // biHeight: colours and mask
	le.PutUint16(buf[12:], 1)                   // biPlanes
	le.PutUint16(buf[14:], 32)                  // biBitCount
	le.PutUint32(buf[16:], 0)                   // BI_RGB
	le.PutUint32(buf[20:], uint32(size*size*4)) // biSizeImage
	for y := 0; y < size; y++ {
		row := 40 + y*size*4
		// Bottom-up, as every Windows bitmap is.
		srcRow := (size - 1 - y) * dst.Stride
		for x := 0; x < size; x++ {
			c := dst.Pix[srcRow+x*4:]
			buf[row+x*4+0] = c[2] // B
			buf[row+x*4+1] = c[1] // G
			buf[row+x*4+2] = c[0] // R
			buf[row+x*4+3] = c[3] // A
		}
	}
	// The mask is left zero: with 32 bits per pixel Windows takes transparency
	// from the alpha channel, and a zero mask means "draw it".
	h, _, _ := procCreateIconFromRes.Call(
		uintptr(unsafe.Pointer(&buf[0])), uintptr(total),
		1 /* fIcon */, 0x00030000, /* version 3 */
		uintptr(size), uintptr(size), 0 /* LR_DEFAULTCOLOR */)
	return h
}
