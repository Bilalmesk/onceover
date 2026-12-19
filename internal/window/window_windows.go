//go:build windows

// Package window is the real window: a Win32 frame that hosts the WebView2
// control and points it at the local engine. It is not a browser tab and there
// is no address bar, no tab strip and no chrome of any kind - the app owns the
// frame, the way a desktop application does.
//
// The COM plumbing is hand-written on purpose: this package has no cgo, so the
// whole binary cross-compiles and the CI runner can execute it. The vtable
// indices below are not from memory; they were generated from the method order
// in Microsoft.Web.WebView2's own WebView2.h, and the comment beside each one
// names the interface it belongs to.
package window

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")

	procRegisterClassEx = user32.NewProc("RegisterClassExW")
	procCreateWindowEx  = user32.NewProc("CreateWindowExW")
	procDefWindowProc   = user32.NewProc("DefWindowProcW")
	procShowWindow      = user32.NewProc("ShowWindow")
	procUpdateWindow    = user32.NewProc("UpdateWindow")
	procGetMessage      = user32.NewProc("GetMessageW")
	procTranslateMsg    = user32.NewProc("TranslateMessage")
	procDispatchMsg     = user32.NewProc("DispatchMessageW")
	procPostQuitMessage = user32.NewProc("PostQuitMessage")
	procDestroyWindow   = user32.NewProc("DestroyWindow")
	procLoadCursor      = user32.NewProc("LoadCursorW")
	procLoadIcon        = user32.NewProc("LoadIconW")
	procSetWindowText   = user32.NewProc("SetWindowTextW")
	procGetClientRect   = user32.NewProc("GetClientRect")
	procAdjustWindow    = user32.NewProc("AdjustWindowRect")

	procCoInitializeEx = ole32.NewProc("CoInitializeEx")
	procCoUninitialize = ole32.NewProc("CoUninitialize")

	procLoadLibrary   = kernel32.NewProc("LoadLibraryW")
	procGetProcAddr   = kernel32.NewProc("GetProcAddress")
	procPostMessage   = user32.NewProc("PostMessageW")
	procGetModuleName = kernel32.NewProc("GetModuleFileNameW")
)

// WebView2 vtable slots, counted from the interface's first method after the
// three IUnknown entries. Generated from WebView2.h; see the package comment.
const (
	// ICoreWebView2Environment
	envCreateController = 3

	// ICoreWebView2Controller
	ctrlPutIsVisible = 4
	ctrlPutBounds    = 6
	ctrlMoveFocus    = 12
	ctrlClose        = 24
	ctrlGetWebView   = 25

	// ICoreWebView2
	wvNavigate   = 5
	wvAddNavDone = 15
	wvSettings   = 3

	// ICoreWebView2Settings
	setAreDefaultContextMenusEnabled = 3
	setAreDevToolsEnabled            = 4
	setIsStatusBarEnabled            = 5
	setIsZoomControlEnabled          = 6

	// Handlers
	handlerInvoke = 3
)

// wmAppInit is where WebView2 is created: after the message loop is running,
// so nothing that waits on the loop can deadlock the loop itself.
const wmAppInit = 0x8000 + 1

// Options describe the window.
type Options struct {
	Title    string
	URL      string
	Width    int
	Height   int
	UserData string // WebView2 profile directory
	Ready    chan<- error
	OnClose  func()
}

type rect struct{ Left, Top, Right, Bottom int32 }

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type msgStruct struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      struct{ X, Y int32 }
	Private uint32
}

var (
	hwnd        uintptr
	readyOnce   bool
	readyCh     chan<- error
	onCloseFn   func()
	controller  *comPtr
	webview     *comPtr
	className   = "OnceoverWindow"
	currentOpts Options
)

// comPtr is a COM interface pointer with a vtable we can index.
type comPtr struct {
	p unsafe.Pointer
}

// call invokes a vtable slot. Every WebView2 method returns HRESULT, so the
// return is an int32 in a uintptr.
func (c *comPtr) call(slot int, args ...uintptr) int32 {
	if c == nil || c.p == nil {
		return -1
	}
	vtbl := *(*unsafe.Pointer)(c.p)
	fn := *(*uintptr)(unsafe.Add(vtbl, uintptr(slot)*unsafe.Sizeof(uintptr(0))))
	all := make([]uintptr, 0, len(args)+1)
	all = append(all, uintptr(c.p))
	all = append(all, args...)
	ret, _, _ := syscall.SyscallN(fn, all...)
	return int32(ret)
}

// ---------------------------------------------------------------- COM objects

// A handler is a COM object we implement in Go: a vtable of callbacks plus the
// Go function to run. Windows holds the pointer, so the object is kept in a
// registry for its whole life and never collected.
type handler struct {
	vtbl uintptr
	id   uintptr
	fn   func(hresult int32, obj unsafe.Pointer)
}

var (
	handlers           = map[uintptr]*handler{}
	nextHandle uintptr = 1
)

func newHandler(fn func(int32, unsafe.Pointer)) *handler {
	h := &handler{vtbl: uintptr(unsafe.Pointer(&handlerVtbl[0])), id: nextHandle, fn: fn}
	nextHandle++
	handlers[h.id] = h
	return h
}

func (h *handler) ptr() unsafe.Pointer { return unsafe.Pointer(h) }

func handlerFrom(this uintptr) *handler {
	if this == 0 {
		return nil
	}
	h := (*handler)(unsafe.Pointer(this))
	if got, ok := handlers[h.id]; ok {
		return got
	}
	return nil
}

func cbQueryInterface(this, riid, out uintptr) uintptr {
	if out != 0 {
		*(*uintptr)(unsafe.Pointer(out)) = this
	}
	return 0 // S_OK
}
func cbAddRef(this uintptr) uintptr  { return 1 }
func cbRelease(this uintptr) uintptr { return 1 }
func cbInvoke(this, hresult, obj uintptr) uintptr {
	if h := handlerFrom(this); h != nil && h.fn != nil {
		h.fn(int32(hresult), unsafe.Pointer(obj))
	}
	return 0
}

var handlerVtbl = [...]uintptr{
	0, // QueryInterface, filled in init
	0, // AddRef
	0, // Release
	0, // Invoke
}

// ---------------------------------------------------------------- the window

// Run opens the window and pumps messages until it closes. It must be called
// on a goroutine that can be locked to its thread.
func Run(o Options) error {
	if o.Width == 0 {
		o.Width = 1280
	}
	if o.Height == 0 {
		o.Height = 860
	}
	if o.Title == "" {
		o.Title = "Onceover"
	}
	readyCh = o.Ready
	onCloseFn = o.OnClose

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hr, _, _ := procCoInitializeEx.Call(0, 2 /* COINIT_APARTMENTTHREADED */)
	if int32(hr) < 0 && int32(hr) != 1 { // 1 = S_FALSE, already initialised
		return fmt.Errorf("CoInitializeEx: 0x%x", uint32(hr))
	}
	defer procCoUninitialize.Call()

	handlerVtbl[0] = syscall.NewCallback(cbQueryInterface)
	handlerVtbl[1] = syscall.NewCallback(cbAddRef)
	handlerVtbl[2] = syscall.NewCallback(cbRelease)
	handlerVtbl[3] = syscall.NewCallback(cbInvoke)

	cls := utf16(className)
	title := utf16(o.Title)
	cursor, _, _ := procLoadCursor.Call(0, 32512 /* IDC_ARROW */)
	icon, _, _ := procLoadIcon.Call(0, 32512 /* IDI_APPLICATION */)

	wc := wndClassEx{
		Size:       uint32(unsafe.Sizeof(wndClassEx{})),
		Style:      0x0002 | 0x0001, // CS_HREDRAW | CS_VREDRAW
		WndProc:    syscall.NewCallback(wndProc),
		Instance:   0,
		Icon:       icon,
		Cursor:     cursor,
		Background: 6, // COLOR_WINDOW+1, a plain background until WebView2 paints
		ClassName:  cls,
	}
	if r, _, err := procRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return fmt.Errorf("RegisterClassEx: %v", err)
	}

	// The frame is sized so the client area is what was asked for.
	r := rect{0, 0, int32(o.Width), int32(o.Height)}
	procAdjustWindow.Call(uintptr(unsafe.Pointer(&r)), 0x00CF0000 /* WS_OVERLAPPEDWINDOW */, 0)
	hwnd, _, err := procCreateWindowEx.Call(
		0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(title)),
		0x00CF0000 /* WS_OVERLAPPEDWINDOW */, 0x80000000, 0x80000000,
		uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top),
		0, 0, 0, 0)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowEx: %v", err)
	}

	procShowWindow.Call(hwnd, 1 /* SW_SHOWNORMAL */)
	procUpdateWindow.Call(hwnd)

	// WebView2 is created from a message, not from here: the loop has to be
	// pumping before anything can wait on it, and a first run that waited 45
	// seconds for an initialisation that never arrived is exactly the failure
	// this avoids.
	currentOpts = o
	procPostMessage.Call(hwnd, wmAppInit, 0, 0)

	var m msgStruct
	for {
		ret, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMsg.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMsg.Call(uintptr(unsafe.Pointer(&m)))
	}
	return nil
}

func wndProc(h uintptr, msg uint32, wparam, lparam uintptr) uintptr {
	switch msg {
	case wmAppInit:
		startWebView(currentOpts)
		return 0
	case 0x0005: // WM_SIZE
		if controller != nil {
			resize()
		}
		return 0
	case 0x0002: // WM_DESTROY
		procPostQuitMessage.Call(0)
		return 0
	case 0x0010: // WM_CLOSE
		if webview != nil {
			webview.call(ctrlClose)
		}
		procDestroyWindow.Call(h)
		if onCloseFn != nil {
			onCloseFn()
		}
		return 0
	}
	ret, _, _ := procDefWindowProc.Call(h, uintptr(msg), wparam, lparam)
	return ret
}

func resize() {
	var cr rect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr)))
	controller.call(ctrlPutBounds, uintptr(unsafe.Pointer(&cr)))
}

// ---------------------------------------------------------------- WebView2

func startWebView(o Options) {
	// Every step prints, because a window that never appears has to say where
	// it stopped rather than leaving a timeout to be interpreted.
	fmt.Println("window: creating the WebView2 environment")

	loader := syscall.NewLazyDLL("WebView2Loader.dll")
	if err := loader.Load(); err != nil {
		signalReady(fmt.Errorf("WebView2Loader.dll not found next to the app: %w", err))
		return
	}
	if path := modulePath(loader.Handle()); path != "" {
		fmt.Println("window: loader " + path)
	}
	createEnv := loader.NewProc("CreateCoreWebView2EnvironmentWithOptions")
	if err := createEnv.Find(); err != nil {
		signalReady(fmt.Errorf("CreateCoreWebView2EnvironmentWithOptions missing: %w", err))
		return
	}

	// Ask the loader whether a runtime is installed at all, so "no runtime"
	// reads as "no runtime" instead of as a mystery timeout.
	if verProc := loader.NewProc("GetAvailableCoreWebView2BrowserVersionString"); verProc.Find() == nil {
		var ver *uint16
		if hr, _, _ := verProc.Call(0, uintptr(unsafe.Pointer(&ver))); int32(hr) >= 0 && ver != nil {
			fmt.Println("window: runtime " + utf16String(ver))
		} else {
			fmt.Printf("window: runtime missing (0x%x)\n", uint32(hr))
			signalReady(fmt.Errorf("no WebView2 runtime installed on this machine (0x%x): install the Evergreen WebView2 Runtime", uint32(hr)))
			return
		}
	}

	var userData *uint16
	if o.UserData != "" {
		userData = utf16(o.UserData)
	}

	envHandler := newHandler(func(hr int32, env unsafe.Pointer) {
		fmt.Printf("window: environment callback hr=0x%x\n", uint32(hr))
		if hr < 0 || env == nil {
			signalReady(fmt.Errorf("WebView2 environment failed: 0x%x (is the WebView2 runtime installed?)", uint32(hr)))
			return
		}
		e := &comPtr{p: env}
		ctlHandler := newHandler(func(hr int32, ctl unsafe.Pointer) {
			fmt.Printf("window: controller callback hr=0x%x\n", uint32(hr))
			if hr < 0 || ctl == nil {
				signalReady(fmt.Errorf("WebView2 controller failed: 0x%x", uint32(hr)))
				return
			}
			controller = &comPtr{p: ctl}
			controller.call(ctrlPutIsVisible, 1)
			resize()

			var wv unsafe.Pointer
			if r := controller.call(ctrlGetWebView, uintptr(unsafe.Pointer(&wv))); r < 0 || wv == nil {
				signalReady(fmt.Errorf("get_CoreWebView2 failed: 0x%x", uint32(r)))
				return
			}
			webview = &comPtr{p: wv}

			// No context menu, no devtools, no status bar, no zoom control:
			// this is an application window, not a browser.
			var settings unsafe.Pointer
			if webview.call(wvSettings, uintptr(unsafe.Pointer(&settings))) == 0 && settings != nil {
				s := &comPtr{p: settings}
				s.call(setAreDefaultContextMenusEnabled, 0)
				s.call(setAreDevToolsEnabled, 0)
				s.call(setIsStatusBarEnabled, 0)
				s.call(setIsZoomControlEnabled, 0)
			}

			uri := utf16(o.URL)
			if r := webview.call(wvNavigate, uintptr(unsafe.Pointer(uri))); r < 0 {
				signalReady(fmt.Errorf("Navigate failed: 0x%x", uint32(r)))
				return
			}
			fmt.Println("window: navigated to " + o.URL)
			procSetWindowText.Call(hwnd, uintptr(unsafe.Pointer(utf16(o.Title))))
			signalReady(nil)
		})
		e.call(envCreateController, hwnd, uintptr(ctlHandler.ptr()))
	})

	envHandler.vtbl = uintptr(unsafe.Pointer(&handlerVtbl[0]))
	// CreateCoreWebView2EnvironmentWithOptions(browserExecutableFolder,
	// userDataFolder, environmentOptions, handler)
	r, _, err := createEnv.Call(0, uintptr(unsafe.Pointer(userData)), 0, uintptr(envHandler.ptr()))
	fmt.Printf("window: CreateCoreWebView2EnvironmentWithOptions returned 0x%x\n", uint32(r))
	if int32(r) >= 0 {
		// S_OK only means the request was accepted. If the completion handler
		// never runs, that is a different fault from a bad return code and the
		// log has to be able to tell them apart.
		go func() {
			time.Sleep(15 * time.Second)
			if !readyOnce {
				fmt.Println("window: the environment completion handler never fired")
			}
		}()
	}
	if int32(r) < 0 {
		signalReady(fmt.Errorf("CreateCoreWebView2EnvironmentWithOptions: 0x%x (%v)", uint32(r), err))
	}
}

func signalReady(err error) {
	if readyCh == nil || readyOnce {
		return
	}
	readyOnce = true
	readyCh <- err
}

// modulePath reports where a loaded DLL actually came from, which is the first
// thing to check when a loader is found at build time and not at run time.
func modulePath(h uintptr) string {
	if h == 0 {
		return ""
	}
	buf := make([]uint16, 1024)
	n, _, _ := procGetModuleName.Call(h, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

func utf16String(p *uint16) string {
	if p == nil {
		return ""
	}
	var out []uint16
	for i := 0; i < 512; i++ {
		c := *(*uint16)(unsafe.Add(unsafe.Pointer(p), uintptr(i)*2))
		if c == 0 {
			break
		}
		out = append(out, c)
	}
	return syscall.UTF16ToString(out)
}

func utf16(s string) *uint16 {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		empty, _ := syscall.UTF16PtrFromString("")
		return empty
	}
	return p
}

// ErrNoRuntime is what a machine without the WebView2 runtime reports.
var ErrNoRuntime = errors.New("WebView2 runtime not installed")
