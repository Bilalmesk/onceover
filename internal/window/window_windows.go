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
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	dwmapi   = syscall.NewLazyDLL("dwmapi.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	ole32    = syscall.NewLazyDLL("ole32.dll")
	oleacc   = syscall.NewLazyDLL("oleacc.dll")
	oleaut   = syscall.NewLazyDLL("oleaut32.dll")

	procAccessibleFromPoint = oleacc.NewProc("AccessibleObjectFromPoint")
	procSysFreeString       = oleaut.NewProc("SysFreeString")

	procRegisterClassEx    = user32.NewProc("RegisterClassExW")
	procCreateWindowEx     = user32.NewProc("CreateWindowExW")
	procDefWindowProc      = user32.NewProc("DefWindowProcW")
	procShowWindow         = user32.NewProc("ShowWindow")
	procUpdateWindow       = user32.NewProc("UpdateWindow")
	procGetMessage         = user32.NewProc("GetMessageW")
	procTranslateMsg       = user32.NewProc("TranslateMessage")
	procDispatchMsg        = user32.NewProc("DispatchMessageW")
	procPostQuitMessage    = user32.NewProc("PostQuitMessage")
	procDestroyWindow      = user32.NewProc("DestroyWindow")
	procLoadCursor         = user32.NewProc("LoadCursorW")
	procLoadIcon           = user32.NewProc("LoadIconW")
	procSetWindowText      = user32.NewProc("SetWindowTextW")
	procGetClientRect      = user32.NewProc("GetClientRect")
	procClientToScreen     = user32.NewProc("ClientToScreen")
	procGetDpiForWindow    = user32.NewProc("GetDpiForWindow")
	procSetProcessDPIAware = user32.NewProc("SetProcessDPIAware")
	procAdjustWindow       = user32.NewProc("AdjustWindowRect")
	procGetWindowRect      = user32.NewProc("GetWindowRect")
	procIsIconic           = user32.NewProc("IsIconic")
	procDwmGetWindowAttr   = dwmapi.NewProc("DwmGetWindowAttribute")
	procFindWindowEx       = user32.NewProc("FindWindowExW")
	procSetFocus           = user32.NewProc("SetFocus")
	procGetFocus           = user32.NewProc("GetFocus")
	procSetForeground      = user32.NewProc("SetForegroundWindow")
	procGetForeground      = user32.NewProc("GetForegroundWindow")
	procBringToTop         = user32.NewProc("BringWindowToTop")
	procGetGUIThreadInfo   = user32.NewProc("GetGUIThreadInfo")
	procWindowFromPoint    = user32.NewProc("WindowFromPoint")
	procGetClassName       = user32.NewProc("GetClassNameW")
	procGetWindowText      = user32.NewProc("GetWindowTextW")
	procGetWindowThreadPID = user32.NewProc("GetWindowThreadProcessId")
	procGetCursorPos       = user32.NewProc("GetCursorPos")
	procSetWindowPos       = user32.NewProc("SetWindowPos")
	procGetParent          = user32.NewProc("GetParent")
	procScreenToClient     = user32.NewProc("ScreenToClient")
	procEnumWindows        = user32.NewProc("EnumWindows")
	procIsWindowVisible    = user32.NewProc("IsWindowVisible")
	procOpenProcess        = kernel32.NewProc("OpenProcess")
	procQueryFullImageName = kernel32.NewProc("QueryFullProcessImageNameW")
	procCloseHandle        = kernel32.NewProc("CloseHandle")

	procCoInitializeEx = ole32.NewProc("CoInitializeEx")
	procCoUninitialize = ole32.NewProc("CoUninitialize")

	procLoadLibrary      = kernel32.NewProc("LoadLibraryW")
	procGetProcAddr      = kernel32.NewProc("GetProcAddress")
	procPostMessage      = user32.NewProc("PostMessageW")
	procGetModuleName    = kernel32.NewProc("GetModuleFileNameW")
	procGetCurrentThread = kernel32.NewProc("GetCurrentThreadId")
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
	wvNavigate      = 5
	wvAddNavDone    = 15
	wvSettings      = 3
	wvGetSource     = 4
	wvAddOnCreate   = 27
	wvExecuteScript = 29
	// ICoreWebView2
	wvCallCDP            = 36
	wvDevToolsReceiver   = 42
	recvAddEvent         = 3
	eventParameterAsJSON = 3

	// ICoreWebView2Settings. Counted from the interface's method order in
	// WebView2.h: get_IsScriptEnabled is 3 and put_IsScriptEnabled is 4, and
	// every property after it is a pair. Getting this off by one does not fail
	// - it turns a setting off instead of on, silently, and a page whose
	// scripts are disabled renders perfectly and does nothing.
	getIsScriptEnabled     = 3
	putIsScriptEnabled     = 4
	putIsWebMessageEnabled = 6
	putScriptDialogs       = 8
	getIsStatusBarEnabled  = 9
	putIsStatusBarEnabled  = 10
	getAreDevToolsEnabled  = 11
	putAreDevToolsEnabled  = 12
	getContextMenusEnabled = 13
	putContextMenusEnabled = 14
	getIsZoomControl       = 17
	putIsZoomControl       = 18

	// Handlers
	handlerInvoke = 3
)

// wmAppInit is where WebView2 is created: after the message loop is running,
// so nothing that waits on the loop can deadlock the loop itself.
const (
	wmAppInit = 0x8000 + 1
	// The controller is created from this message, on the thread that owns the
	// window and pumps its queue. Creating it inside the environment callback
	// is not the same thing: WebView2 may deliver that callback on a thread of
	// its own, and a completion posted to a thread with no pump never arrives.
	wmAppMakeController = 0x8000 + 2
	// A script to run in the page, on the thread that owns the page.
	wmAppEval = 0x8000 + 3
	// A piece of work to run on the thread that owns the window.
	wmAppTask = 0x8000 + 4
)

// Options describe the window.
type Options struct {
	Title    string
	URL      string
	Width    int
	Height   int
	UserData string // WebView2 profile directory
	// EarlyScript runs before any of the page's own scripts, on every
	// navigation. It is the only place an error thrown by the page's first
	// script can still be caught.
	EarlyScript string
	Ready       chan<- error
	OnClose     func()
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
	stage       = "starting"
	currentOpts Options
	pendingEnv  *comPtr
	// navHandler is held here so the garbage collector cannot take it while
	// WebView2 still holds a pointer to it.
	navHandler *handler
	uiThreadID uint32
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

// addRef bumps the object's reference count. Slots 0..2 are IUnknown.
func (c *comPtr) addRef() { c.call(1) }

// release drops a reference.
func (c *comPtr) release() { c.call(2) }

// ---------------------------------------------------------------- COM objects

// A handler is a COM object we implement in Go: a vtable of callbacks plus the
// Go function to run. Windows holds the pointer, so the object is kept in a
// registry for its whole life and never collected.
type handler struct {
	vtbl uintptr
	id   uintptr
	iid  [16]byte
	refs int64
	fn   func(hresult int32, obj unsafe.Pointer)
}

// The IIDs are from WebView2.h, not from memory.
var (
	iidUnknown = guidBytes("00000000-0000-0000-c000-000000000046")
	iidEnvDone = guidBytes("4e8a3389-c9d8-4bd2-b6b5-124fee6cc14d")
	iidCtlDone = guidBytes("6c4819f3-c9b7-4260-8127-c9f5bde7f68c")
	// ICoreWebView2NavigationCompletedEventHandler, from WebView2.h.
	iidNavDone = guidBytes("d33a35bf-1c49-4f98-93ab-006e0533fe1c")
	// ICoreWebView2ExecuteScriptCompletedHandler, from WebView2.h.
	iidScriptDone = guidBytes("49511172-cc67-4bca-9923-137112f4c4cc")
	// ICoreWebView2AddScriptToExecuteOnDocumentCreatedCompletedHandler.
	iidAddScriptDone = guidBytes("b99369f3-9b11-47b5-bc6f-8e7895fcea17")
	// ICoreWebView2DevToolsProtocolEventReceivedEventHandler and the handler
	// for CallDevToolsProtocolMethod, both from WebView2.h.
	iidDevToolsEvent    = guidBytes("e2fda4be-5456-406c-a261-3d452138362c")
	iidCallCDPCompleted = guidBytes("5c4889f0-5ef6-4c5a-952c-d8f1b92d0574")
)

// guidBytes turns the text form into the 16 bytes Windows compares, in the
// order it compares them: the first three fields little-endian.
func guidBytes(s string) [16]byte {
	var g [16]byte
	hexVal := func(c byte) byte {
		switch {
		case c >= '0' && c <= '9':
			return c - '0'
		case c >= 'a' && c <= 'f':
			return c - 'a' + 10
		case c >= 'A' && c <= 'F':
			return c - 'A' + 10
		}
		return 0
	}
	clean := make([]byte, 0, 32)
	for i := 0; i < len(s); i++ {
		if s[i] != '-' {
			clean = append(clean, s[i])
		}
	}
	if len(clean) != 32 {
		return g
	}
	b := make([]byte, 16)
	for i := 0; i < 16; i++ {
		b[i] = hexVal(clean[i*2])<<4 | hexVal(clean[i*2+1])
	}
	// Data1, Data2 and Data3 are little-endian on the wire.
	g[0], g[1], g[2], g[3] = b[3], b[2], b[1], b[0]
	g[4], g[5] = b[5], b[4]
	g[6], g[7] = b[7], b[6]
	copy(g[8:], b[8:])
	return g
}

var (
	handlers           = map[uintptr]*handler{}
	nextHandle uintptr = 1
)

func newHandler(iid [16]byte, fn func(int32, unsafe.Pointer)) *handler {
	h := &handler{vtbl: uintptr(unsafe.Pointer(&handlerVtbl[0])), id: nextHandle, iid: iid, fn: fn}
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

const eNoInterface = 0x80004002

// cbQueryInterface answers honestly. Saying yes to an interface we do not
// implement hands WebView2 a vtable with nothing behind the slots it is about
// to call, which is a jump into whatever follows the array.
func cbQueryInterface(this, riid, out uintptr) uintptr {
	h := handlerFrom(this)
	if h == nil || out == 0 {
		return eNoInterface
	}
	var asked [16]byte
	if riid != 0 {
		copy(asked[:], unsafe.Slice((*byte)(unsafe.Pointer(riid)), 16))
	}
	if asked != iidUnknown && asked != h.iid {
		return eNoInterface
	}
	*(*uintptr)(unsafe.Pointer(out)) = this
	return 0
}

func cbAddRef(this uintptr) uintptr {
	if h := handlerFrom(this); h != nil {
		return uintptr(atomic.AddInt64(&h.refs, 1))
	}
	return 1
}

func cbRelease(this uintptr) uintptr {
	if h := handlerFrom(this); h != nil {
		return uintptr(atomic.AddInt64(&h.refs, -1))
	}
	return 0
}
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

	tid, _, _ := procGetCurrentThread.Call()
	uiThreadID = uint32(tid)
	fmt.Printf("window: ui thread %d\n", uiThreadID)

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
	var err error
	hwnd, _, err = procCreateWindowEx.Call(
		0, uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(title)),
		0x00CF0000 /* WS_OVERLAPPEDWINDOW */, 0x80000000, 0x80000000,
		uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top),
		0, 0, 0, 0)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowEx: %v", err)
	}

	fmt.Printf("window: handle 0x%x created\n", hwnd)
	installIcon()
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
	case wmAppMakeController:
		makeController()
		return 0
	case wmAppEval:
		runEval()
		return 0
	case wmAppTask:
		runUITask()
		return 0
	case wmTray:
		trayClicked(lparam)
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
		HideTrayNotice()
		shutdown()
		procDestroyWindow.Call(h)
		if onCloseFn != nil {
			onCloseFn()
		}
		return 0
	}
	ret, _, _ := procDefWindowProc.Call(h, uintptr(msg), wparam, lparam)
	return ret
}

// shutdown closes the WebView2 controller and drops the references this
// package holds. Skipping it leaves Chromium to tear itself down while the
// process is exiting, which is where a shutdown complaint comes from.
func shutdown() {
	if controller != nil {
		controller.call(ctrlClose)
		controller.release()
		controller = nil
	}
	if webview != nil {
		webview.release()
		webview = nil
	}
	if pendingEnv != nil {
		pendingEnv.release()
		pendingEnv = nil
	}
	fmt.Println("window: controller closed")
}

// Close asks the window to close, which runs the shutdown path above.
func Close() {
	if hwnd != 0 {
		procPostMessage.Call(hwnd, 0x0010 /* WM_CLOSE */, 0, 0)
	}
}

func resize() {
	var cr rect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr)))
	controller.call(ctrlPutBounds, uintptr(unsafe.Pointer(&cr)))
}

// ---------------------------------------------------------------- WebView2

func startWebView(o Options) {
	setStage("creating the WebView2 environment")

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

	envHandler := newHandler(iidEnvDone, func(hr int32, env unsafe.Pointer) {
		ctid, _, _ := procGetCurrentThread.Call()
		fmt.Printf("window: environment callback hr=0x%x on thread %d (ui %d)\n", uint32(hr), uint32(ctid), uiThreadID)
		if hr < 0 || env == nil {
			signalReady(fmt.Errorf("WebView2 environment failed: 0x%x (is the WebView2 runtime installed?)", uint32(hr)))
			return
		}
		// The controller is created from the window's own message loop, not
		// from here: this callback may be running on a thread that does not
		// pump, and a completion posted to such a thread never arrives.
		// The object belongs to the callback; keeping it means taking a
		// reference, or it is released the moment the callback returns.
		pendingEnv = &comPtr{p: env}
		pendingEnv.addRef()
		setStage("environment created")
		if ok, _, err := procPostMessage.Call(hwnd, wmAppMakeController, 0, 0); ok == 0 {
			signalReady(fmt.Errorf("could not ask the window to create the controller (hwnd %d): %v", hwnd, err))
			return
		}
	})

	r, _, err := createEnv.Call(0, uintptr(unsafe.Pointer(userData)), 0, uintptr(envHandler.ptr()))
	fmt.Printf("window: CreateCoreWebView2EnvironmentWithOptions returned 0x%x\n", uint32(r))
	if int32(r) < 0 {
		signalReady(fmt.Errorf("CreateCoreWebView2EnvironmentWithOptions: 0x%x (%v)", uint32(r), err))
		return
	}
	go watchdog(20 * time.Second)
}

// makeController runs on the window's thread, inside its message loop.
func makeController() {
	setStage("creating the controller")
	if pendingEnv == nil {
		signalReady(errors.New("controller asked for with no environment"))
		return
	}
	ctlHandler := newHandler(iidCtlDone, func(hr int32, ctl unsafe.Pointer) {
		ctid, _, _ := procGetCurrentThread.Call()
		fmt.Printf("window: controller callback hr=0x%x on thread %d (ui %d)\n", uint32(hr), uint32(ctid), uiThreadID)
		if hr < 0 || ctl == nil {
			signalReady(fmt.Errorf("WebView2 controller failed: 0x%x", uint32(hr)))
			return
		}
		controller = &comPtr{p: ctl}
		controller.addRef()
		controller.call(ctrlPutIsVisible, 1)
		resize()

		var wv unsafe.Pointer
		if r := controller.call(ctrlGetWebView, uintptr(unsafe.Pointer(&wv))); r < 0 || wv == nil {
			signalReady(fmt.Errorf("get_CoreWebView2 failed: 0x%x", uint32(r)))
			return
		}
		webview = &comPtr{p: wv}

		// No context menu, no devtools, no status bar, no zoom control: this
		// is an application window, not a browser.
		var settings unsafe.Pointer
		if webview.call(wvSettings, uintptr(unsafe.Pointer(&settings))) == 0 && settings != nil {
			s := &comPtr{p: settings}
			// JavaScript on, explicitly. This is the setting that decides
			// whether the page's own scripts run at all; the app's ExecuteScript
			// calls work either way, so a page with it off looks alive to the
			// app and dead to a person.
			s.call(putIsScriptEnabled, 1)
			s.call(putContextMenusEnabled, 0)
			s.call(putAreDevToolsEnabled, 0)
			s.call(putIsStatusBarEnabled, 0)
			s.call(putIsZoomControl, 0)
			// Every setting written above is read back and printed. A slot that
			// is off by one does not fail: it silently writes to the wrong
			// property, and the only way to see that is to ask what the value
			// actually is afterwards.
			for _, v := range []struct {
				name string
				slot int
			}{
				{"scripts enabled", getIsScriptEnabled},
				{"status bar", getIsStatusBarEnabled},
				{"devtools", getAreDevToolsEnabled},
				{"context menus", getContextMenusEnabled},
				{"zoom control", getIsZoomControl},
			} {
				var got int32 = -1
				if r := s.call(v.slot, uintptr(unsafe.Pointer(&got))); r == 0 {
					fmt.Printf("window: setting %s: %v\n", v.name, got != 0)
				} else {
					fmt.Printf("window: setting %s: could not be read (0x%x)\n", v.name, uint32(r))
				}
			}
		}

		// The handler goes on before the navigation starts. Waiting for a
		// completion that was only subscribed to afterwards is how a window
		// reports "navigated" for a page it never heard from again: Navigate
		// returning S_OK means the request was accepted, nothing more.
		navHandler = newHandler(iidNavDone, func(hr int32, args unsafe.Pointer) {
			loaded, webErr := false, int32(-1)
			if args != nil {
				a := &comPtr{p: args}
				var ok int32
				if a.call(3, uintptr(unsafe.Pointer(&ok))) == 0 {
					loaded = ok != 0
				}
				var st int32
				if a.call(4, uintptr(unsafe.Pointer(&st))) == 0 {
					webErr = st
				}
			}
			if loaded {
				setStage("page loaded: " + pageSource())
				signalReady(nil)
				return
			}
			setStage(fmt.Sprintf("page failed to load (web error %d)", webErr))
			signalReady(fmt.Errorf("the page did not load (web error %d): %s", webErr, currentOpts.URL))
		})
		var navToken uint64
		if r := webview.call(wvAddNavDone, uintptr(navHandler.ptr()), uintptr(unsafe.Pointer(&navToken))); r < 0 {
			signalReady(fmt.Errorf("AddNavigationCompleted: 0x%x", uint32(r)))
			return
		}
		if currentOpts.EarlyScript != "" {
			js := utf16(currentOpts.EarlyScript)
			ah := newHandler(iidAddScriptDone, func(hr int32, _ unsafe.Pointer) {
				if hr < 0 {
					fmt.Printf("window: the early script was not installed: 0x%x\n", uint32(hr))
				}
			})
			keepAlive(ah)
			var scriptToken uint64
			if r := webview.call(wvAddOnCreate, uintptr(unsafe.Pointer(js)), uintptr(ah.ptr()), uintptr(unsafe.Pointer(&scriptToken))); r < 0 {
				fmt.Printf("window: AddScriptToExecuteOnDocumentCreated: 0x%x\n", uint32(r))
			}
		}
		uri := utf16(currentOpts.URL)
		if r := webview.call(wvNavigate, uintptr(unsafe.Pointer(uri))); r < 0 {
			signalReady(fmt.Errorf("Navigate failed: 0x%x", uint32(r)))
			return
		}
		setStage("asked to navigate to " + currentOpts.URL)
	})

	if hwnd == 0 {
		signalReady(errors.New("no window handle to parent the controller to"))
		return
	}
	fmt.Printf("window: handle 0x%x at the controller call\n", hwnd)
	r := pendingEnv.call(envCreateController, hwnd, uintptr(ctlHandler.ptr()))
	fmt.Printf("window: CreateCoreWebView2Controller returned 0x%x (hwnd %d, thread %d)\n", uint32(r), hwnd, uiThreadID)
	if r < 0 {
		signalReady(fmt.Errorf("CreateCoreWebView2Controller: 0x%x", uint32(r)))
		return
	}
	go watchdog(25 * time.Second)
}

// pageSource is the url the page is actually showing, read from WebView2
// rather than assumed from what was asked for.
func pageSource() string {
	if webview == nil {
		return "(no page)"
	}
	var p *uint16
	if r := webview.call(wvGetSource, uintptr(unsafe.Pointer(&p))); r < 0 || p == nil {
		return "(unknown)"
	}
	return utf16String(p)
}

// evalRequest is one script run on the window's thread, where the WebView2
// objects live, with its answer coming back to whoever asked.
type evalRequest struct {
	script string
	out    chan evalResult
}

type evalResult struct {
	text string
	err  error
}

var evalQueue = make(chan evalRequest, 8)

// keptAlive holds the handlers WebView2 still points at, so the garbage
// collector cannot take one while it is waiting to be called.
var (
	keepMu        sync.Mutex
	keepAliveList []*handler
)

func keepAlive(h *handler) {
	keepMu.Lock()
	keepAliveList = append(keepAliveList, h)
	keepMu.Unlock()
}

// Eval asks the page a question and returns what it answered, as JSON. It is
// how the app finds out what its own window is showing instead of waiting for
// the page to volunteer it.
func Eval(script string, timeout time.Duration) (string, error) {
	req := evalRequest{script: script, out: make(chan evalResult, 1)}
	select {
	case evalQueue <- req:
	default:
		return "", errors.New("too many script requests in flight")
	}
	if hwnd == 0 {
		return "", errors.New("no window")
	}
	if r, _, err := procPostMessage.Call(hwnd, wmAppEval, 0, 0); r == 0 {
		return "", fmt.Errorf("could not ask the window to run a script: %v", err)
	}
	select {
	case res := <-req.out:
		return res.text, res.err
	case <-time.After(timeout):
		return "", fmt.Errorf("the page did not answer within %s", timeout)
	}
}

// runEval is called on the window's thread, inside its message loop.
func runEval() {
	select {
	case req := <-evalQueue:
		if webview == nil {
			req.out <- evalResult{"", errors.New("the window has no page")}
			return
		}
		js := utf16(req.script)
		h := newHandler(iidScriptDone, func(hr int32, arg unsafe.Pointer) {
			if hr < 0 {
				req.out <- evalResult{"", fmt.Errorf("the page's script failed: 0x%x", uint32(hr))}
				return
			}
			out := ""
			if arg != nil {
				out = utf16String((*uint16)(arg))
			}
			req.out <- evalResult{out, nil}
		})
		keepAlive(h)
		if r := webview.call(wvExecuteScript, uintptr(unsafe.Pointer(js)), uintptr(h.ptr())); r < 0 {
			req.out <- evalResult{"", fmt.Errorf("ExecuteScript: 0x%x", uint32(r))}
		}
	default:
	}
}

// watchdog names the fault that has no error code: a request that was accepted
// and whose completion never came back. It prints the stage the window actually
// reached, so the message cannot describe the wrong step.
func watchdog(d time.Duration) {
	time.Sleep(d)
	if !readyOnce {
		fmt.Printf("window: still waiting after %s, stuck at: %s\n", d, stage)
	}
}

// setStage records how far the window got, so a watchdog can name the step
// that stopped rather than the step it was written next to.
func setStage(s string) {
	stage = s
	fmt.Println("window: " + s)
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

// Geometry is what a click needs to be placed correctly: the window's rectangle
// and its client's, where the client starts on the screen, the DPI the window is
// drawn at, and whether the point conversion agrees with the client rectangle.
// All of it is reported so a miss names the number that was wrong.
type Geometry struct {
	Window  [4]int
	Client  [4]int
	OriginX int
	OriginY int
	DPI     int
	Scale   float64
}

// PageRect reports the window, its client area, where the client starts on the
// screen and the scale the page is drawn at.
func PageRect() (Geometry, bool) {
	var g Geometry
	g.Scale = 1
	if hwnd == 0 {
		return g, false
	}
	var wr struct{ Left, Top, Right, Bottom int32 }
	if r, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr))); r != 0 {
		g.Window = [4]int{int(wr.Left), int(wr.Top), int(wr.Right - wr.Left), int(wr.Bottom - wr.Top)}
	}
	var cr struct{ Left, Top, Right, Bottom int32 }
	if r, _, _ := procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr))); r != 0 {
		g.Client = [4]int{int(cr.Left), int(cr.Top), int(cr.Right - cr.Left), int(cr.Bottom - cr.Top)}
	}
	var pt struct{ X, Y int32 }
	if r, _, _ := procClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&pt))); r == 0 {
		return g, false
	}
	g.OriginX, g.OriginY = int(pt.X), int(pt.Y)
	if procGetDpiForWindow.Find() == nil {
		if dpi, _, _ := procGetDpiForWindow.Call(hwnd); dpi > 0 {
			g.DPI = int(dpi)
			g.Scale = float64(dpi) / 96.0
		}
	}
	return g, true
}

// FocusInfo is what the system says about the focus after the app asked for
// it: which window is active, which one has the keyboard focus, and whether
// that focus is on the page inside the frame.
type FocusInfo struct {
	Foreground bool
	Active     uintptr
	Focus      uintptr
	Child      uintptr
	OnPage     bool
}

// guiThreadInfo is GUITHREADINFO.
type guiThreadInfo struct {
	CbSize        uint32
	Flags         uint32
	HwndActive    uintptr
	HwndFocus     uintptr
	HwndCapture   uintptr
	HwndMenuOwner uintptr
	HwndMoveSize  uintptr
	HwndCaret     uintptr
	RcCaret       [4]int32
}

// FocusPage brings the window to the front and puts the keyboard focus on the
// page inside it, then asks the system what actually happened. GetFocus answers
// for the calling thread, so the answer is read with GetGUIThreadInfo for the
// window's own thread instead of guessed at.
func FocusPage() FocusInfo {
	var info FocusInfo
	if hwnd == 0 {
		return info
	}
	_ = OnUIThread(func() {
		procBringToTop.Call(hwnd)
		procSetForeground.Call(hwnd)
		// The page lives in a child window WebView2 created; the first child
		// of the frame is it.
		child, _, _ := procFindWindowEx.Call(hwnd, 0, 0, 0)
		info.Child = child
		if child != 0 {
			procSetFocus.Call(child)
		}
	}, 5*time.Second)

	var gti guiThreadInfo
	gti.CbSize = uint32(unsafe.Sizeof(gti))
	if r, _, _ := procGetGUIThreadInfo.Call(uintptr(uiThreadID), uintptr(unsafe.Pointer(&gti))); r != 0 {
		info.Active = gti.HwndActive
		info.Focus = gti.HwndFocus
	}
	fg, _, _ := procGetForeground.Call()
	info.Foreground = fg == hwnd
	info.OnPage = info.Focus != 0 && (info.Focus == info.Child || info.Focus == hwnd)
	return info
}

// uiTask is a function to run on the window's thread, where the window and the
// WebView2 objects live.
type uiTask struct {
	fn   func()
	done chan struct{}
}

var uiQueue = make(chan uiTask, 8)

// OnUIThread runs fn on the thread that owns the window and waits for it.
func OnUIThread(fn func(), timeout time.Duration) error {
	t := uiTask{fn: fn, done: make(chan struct{})}
	select {
	case uiQueue <- t:
	default:
		return errors.New("the window is busy")
	}
	if hwnd == 0 {
		return errors.New("no window")
	}
	if r, _, err := procPostMessage.Call(hwnd, wmAppTask, 0, 0); r == 0 {
		return fmt.Errorf("could not ask the window to run a task: %v", err)
	}
	select {
	case <-t.done:
		return nil
	case <-time.After(timeout):
		return fmt.Errorf("the window did not run the task within %s", timeout)
	}
}

func runUITask() {
	select {
	case t := <-uiQueue:
		t.fn()
		close(t.done)
	default:
	}
}

// ClientOrigin says where the window's client area starts on the screen, and
// the scale its page's pixels are drawn at. A click from outside the page has
// to be placed on the glass, and only the window knows where it is.
func ClientOrigin() (x, y int, scale float64, ok bool) {
	scale = 1
	if hwnd == 0 {
		return 0, 0, scale, false
	}
	var pt struct{ X, Y int32 }
	if r, _, _ := procClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&pt))); r == 0 {
		return 0, 0, scale, false
	}
	// When the process is not DPI aware Windows hands back 96 and draws the
	// page in the same virtual pixels the mouse APIs use; when it is aware the
	// page's pixels are smaller than the screen's and the ratio is the scale.
	if procGetDpiForWindow.Find() == nil {
		if dpi, _, _ := procGetDpiForWindow.Call(hwnd); dpi > 0 {
			scale = float64(dpi) / 96.0
		}
	}
	return int(pt.X), int(pt.Y), scale, true
}

// MakeDPIAware tells Windows the process draws in real pixels. It is called
// before the window exists, so the window, the page inside it and the capture
// all use the same pixels from the start; becoming aware later moves every
// coordinate the app has already computed.
func MakeDPIAware() {
	procSetProcessDPIAware.Call()
}

// classOf and titleOf name a window, so a log line can say which one it means.
func classOf(h uintptr) string {
	var b [256]uint16
	n, _, _ := procGetClassName.Call(h, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	return string(utf16Slice(b[:n]))
}

func titleOf(h uintptr) string {
	var b [256]uint16
	n, _, _ := procGetWindowText.Call(h, uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)))
	return string(utf16Slice(b[:n]))
}

func utf16Slice(b []uint16) []rune {
	out := make([]rune, 0, len(b))
	for _, v := range b {
		if v == 0 {
			break
		}
		out = append(out, rune(v))
	}
	return out
}

// CursorPos is where the pointer is, in screen pixels.
func CursorPos() (int, int, bool) {
	var pt struct{ X, Y int32 }
	if r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); r == 0 {
		return 0, 0, false
	}
	return int(pt.X), int(pt.Y), true
}

// WindowUnder names the window the system would give a click at that point to.
// If it is not ours, nothing about focusing our window will help.
func WindowUnder(x, y int) (h uintptr, class, title string, pid uint32, image string) {
	packed := uintptr(uint64(uint32(x)) | uint64(uint32(y))<<32)
	h, _, _ = procWindowFromPoint.Call(packed)
	if h == 0 {
		return 0, "", "", 0, ""
	}
	procGetWindowThreadPID.Call(h, uintptr(unsafe.Pointer(&pid)))
	return h, classOf(h), titleOf(h), pid, imageName(pid)
}

// WindowAt is the window the system would give a click at that point to, and
// nothing else about it: the low-level hook that asks has milliseconds to
// return, so this is one call and no process lookups.
func WindowAt(x, y int) uintptr {
	packed := uintptr(uint64(uint32(x)) | uint64(uint32(y))<<32)
	h, _, _ := procWindowFromPoint.Call(packed)
	return h
}

// Owner is the window that owns this one: for a menu or a popup that is the
// application's frame, for a dialog it is the window it was opened from. A menu
// is the window a click on its items lands in, and it is gone the moment the
// menu closes, so the owner is what a take can still be cut to.
func Owner(h uintptr) uintptr {
	const gaRootOwner = 3
	r, _, _ := procGetAncestor.Call(h, gaRootOwner)
	if r == 0 {
		return 0
	}
	return r
}

// PidOf is the process a window belongs to. Handles are reused after a window
// is destroyed, so a handle that still resolves is not proof that it is still
// the same window; the process it belongs to is the cheap check that it is.
func PidOf(h uintptr) uint32 {
	var pid uint32
	procGetWindowThreadPID.Call(h, uintptr(unsafe.Pointer(&pid)))
	return pid
}

// TitleOf is a window's title, by handle. WindowUnder answers for the control a
// click lands on, and a control usually has no title of its own, so the name of
// the window that was cut to has to be asked of the window.
func TitleOf(h uintptr) string { return titleOf(h) }

var procGetAncestor = user32.NewProc("GetAncestor")

// Root is the top-level window a handle belongs to. A click on a child control
// reports the child's handle, and the window to cut a take to is the window the
// control lives in, not the control.
func Root(h uintptr) uintptr {
	const gaRoot = 2
	r, _, _ := procGetAncestor.Call(h, gaRoot)
	if r == 0 {
		return h
	}
	return r
}

// OurWindows lists the frame and the children it owns, so a log line can say
// which handle the page actually is.
func OurWindows() []string {
	out := []string{fmt.Sprintf("frame 0x%x %s %q", hwnd, classOf(hwnd), titleOf(hwnd))}
	var after uintptr
	for i := 0; i < 20; i++ {
		c, _, _ := procFindWindowEx.Call(hwnd, after, 0, 0)
		if c == 0 {
			break
		}
		out = append(out, fmt.Sprintf("child 0x%x %s %q", c, classOf(c), titleOf(c)))
		after = c
	}
	return out
}

// SetTopmost puts the window above everything else, or back in the normal
// order. A console left in front of the app is the ordinary reason a click at
// the right point reaches the wrong window.
func SetTopmost(on bool) {
	if hwnd == 0 {
		return
	}
	const (
		hwndTopmost    = ^uintptr(0)     // -1
		hwndNotTopmost = ^uintptr(0) - 1 // -2
		swpNoMove      = 0x0002
		swpNoSize      = 0x0001
		swpNoActivate  = 0x0010
	)
	insert := hwndNotTopmost
	if on {
		insert = hwndTopmost
	}
	procSetWindowPos.Call(hwnd, insert, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
}

// FocusResult is what came of asking for the focus, including the call's own
// answer, because a silent failure there looks exactly like input going nowhere.
type FocusResult struct {
	SetFocusOK  bool
	SetFocusErr uintptr
	Focus       uintptr
	Active      uintptr
	Child       uintptr
	OnPage      bool
	Foreground  bool
}

// FocusPageNow brings the window forward, puts the focus on the page child and
// reports the system's own view of the result.
func FocusPageNow() FocusResult {
	var fr FocusResult
	if hwnd == 0 {
		return fr
	}
	_ = OnUIThread(func() {
		procBringToTop.Call(hwnd)
		procSetForeground.Call(hwnd)
		child, _, _ := procFindWindowEx.Call(hwnd, 0, 0, 0)
		fr.Child = child
		if child != 0 {
			r, _, errno := procSetFocus.Call(child)
			fr.SetFocusOK = r != 0
			fr.SetFocusErr = uintptr(errno.(syscall.Errno))
		}
	}, 5*time.Second)

	var gti guiThreadInfo
	gti.CbSize = uint32(unsafe.Sizeof(gti))
	if r, _, _ := procGetGUIThreadInfo.Call(uintptr(uiThreadID), uintptr(unsafe.Pointer(&gti))); r != 0 {
		fr.Active = gti.HwndActive
		fr.Focus = gti.HwndFocus
	}
	fg, _, _ := procGetForeground.Call()
	fr.Foreground = fg == hwnd
	fr.OnPage = fr.Focus != 0 && (fr.Focus == fr.Child || fr.Focus == hwnd)
	return fr
}

// IsOurWindowAt says whether the point on screen belongs to this app, asked
// where the answer is a fact rather than a guess.
func IsOurWindowAt(x, y int) bool {
	packed := uintptr(uint64(uint32(x)) | uint64(uint32(y))<<32)
	h, _, _ := procWindowFromPoint.Call(packed)
	return h != 0 && IsOurWindow(h)
}

// GetOutOfTheWay minimises the app's own window. While a task is being
// recorded, this window is not part of the task: it must not sit on top of the
// thing being taught, and it must not be in the picture.
func GetOutOfTheWay() {
	if hwnd == 0 {
		return
	}
	procShowWindow.Call(hwnd, 6 /* SW_MINIMIZE */)
}

// ComeBack brings the app's window back after a recording, in front.
func ComeBack() {
	if hwnd == 0 {
		return
	}
	procShowWindow.Call(hwnd, 9 /* SW_RESTORE */)
	procBringToTop.Call(hwnd)
	procSetForeground.Call(hwnd)
}

// Iconic reports whether the app's window is minimised, which is where it
// belongs while a task is being recorded.
func Iconic() bool {
	if hwnd == 0 {
		return false
	}
	r, _, _ := procIsIconic.Call(hwnd)
	return r != 0
}

// Title is the app window's own title, so a recording can tell the difference
// between the app that was doing the task and this one.
func Title() string {
	if hwnd == 0 {
		return ""
	}
	return titleOf(hwnd)
}

// FrameRect is a window as it is drawn: the visible frame, without the shadow
// Windows puts around it. GetWindowRect on a modern window includes an
// invisible resize border, and that border is exactly the strip of desktop that
// ends up down the side of a take cut to the rectangle it returns.
func FrameRect(h uintptr) ([4]int, bool) {
	if h == 0 {
		return [4]int{}, false
	}
	const dwmwaExtendedFrameBounds = 9
	var r struct{ Left, Top, Right, Bottom int32 }
	if hr, _, _ := procDwmGetWindowAttr.Call(h, dwmwaExtendedFrameBounds,
		uintptr(unsafe.Pointer(&r)), unsafe.Sizeof(r)); hr == 0 {
		if w, hh := int(r.Right-r.Left), int(r.Bottom-r.Top); w > 0 && hh > 0 {
			return [4]int{int(r.Left), int(r.Top), w, hh}, true
		}
	}
	// No DWM, or it would not answer: the plain rectangle is still better than
	// no rectangle.
	return RectOf(h)
}

// RectOf is a window's rectangle on screen.
func RectOf(h uintptr) ([4]int, bool) {
	var wr struct{ Left, Top, Right, Bottom int32 }
	if h == 0 {
		return [4]int{}, false
	}
	if r, _, _ := procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&wr))); r == 0 {
		return [4]int{}, false
	}
	w, hh := int(wr.Right-wr.Left), int(wr.Bottom-wr.Top)
	if w <= 0 || hh <= 0 {
		return [4]int{}, false
	}
	return [4]int{int(wr.Left), int(wr.Top), w, hh}, true
}

// IsOurWindow says whether a handle belongs to the frame, which is the only
// question that matters when a click lands somewhere unexpected. WebView2's
// windows are grandchildren of the frame, not children, so the parent chain is
// walked rather than compared one level deep.
func IsOurWindow(h uintptr) bool {
	for i := 0; i < 12 && h != 0; i++ {
		if h == hwnd {
			return true
		}
		h, _, _ = procGetParent.Call(h)
	}
	return false
}

// imageName is the executable behind a window, so a log line can say whether a
// window belongs to this app, to another copy of it, or to the browser engine.
func imageName(pid uint32) string {
	const queryLimited = 0x1000
	h, _, _ := procOpenProcess.Call(queryLimited, 0, uintptr(pid))
	if h == 0 {
		return "?"
	}
	defer procCloseHandle.Call(h)
	var buf [512]uint16
	size := uint32(len(buf))
	if r, _, _ := procQueryFullImageName.Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size))); r == 0 {
		return "?"
	}
	full := string(utf16Slice(buf[:size]))
	if i := strings.LastIndexAny(full, `\/`); i >= 0 {
		full = full[i+1:]
	}
	return full
}

// TopWindows lists the visible top-level windows whose executable name contains
// the filter, with their handles, processes, classes and rectangles. A stale
// copy of the app sitting on screen is invisible from inside the app; this is
// how it becomes a line in a log.
func TopWindows(filter string) []string {
	var out []string
	cb := syscall.NewCallback(func(h uintptr, _ uintptr) uintptr {
		vis, _, _ := procIsWindowVisible.Call(h)
		if vis == 0 {
			return 1
		}
		var pid uint32
		procGetWindowThreadPID.Call(h, uintptr(unsafe.Pointer(&pid)))
		img := imageName(pid)
		if filter != "" && !strings.Contains(strings.ToLower(img), strings.ToLower(filter)) {
			return 1
		}
		var wr struct{ Left, Top, Right, Bottom int32 }
		procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&wr)))
		out = append(out, fmt.Sprintf("0x%x pid %d %s %s %q rect %d,%d %dx%d",
			h, pid, img, classOf(h), titleOf(h),
			int(wr.Left), int(wr.Top), int(wr.Right-wr.Left), int(wr.Bottom-wr.Top)))
		return 1
	})
	procEnumWindows.Call(cb, 0)
	return out
}

// MoveWindow places a window that is not ours, which is how a recorded task is
// set up somewhere it can be seen: a window the shell dropped wherever it liked
// is a task nobody can watch, and it makes the frame a take is cut to
// unpredictable.
func MoveWindow(h uintptr, x, y, w, hh int) bool {
	if h == 0 {
		return false
	}
	r, _, _ := procSetWindowPos.Call(h, 0, uintptr(x), uintptr(y), uintptr(w), uintptr(hh), 0x0004) // SWP_NOZORDER
	return r != 0
}

// MoveTo puts the window at a place on the screen, so a corner can be chosen
// that nothing else covers.
func MoveTo(x, y, w, h int) bool {
	if hwnd == 0 {
		return false
	}
	r, _, _ := procSetWindowPos.Call(hwnd, 0, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0x0004) // SWP_NOZORDER
	return r != 0
}

// PostClick sends the three mouse messages a click produces to one window, with
// the point in that window's own client coordinates. It is the path a renderer
// handles; unlike SendInput it does not depend on the window being in front.
func PostClick(h uintptr, screenX, screenY int) error {
	if h == 0 {
		return errors.New("no window to click")
	}
	var pt struct{ X, Y int32 }
	pt.X, pt.Y = int32(screenX), int32(screenY)
	if r, _, _ := procScreenToClient.Call(h, uintptr(unsafe.Pointer(&pt))); r == 0 {
		return fmt.Errorf("could not convert %d,%d into the window's own coordinates", screenX, screenY)
	}
	fmt.Printf("window: the point is %d,%d in the target window's client area\n", pt.X, pt.Y)
	const (
		wmMouseMove   = 0x0200
		wmLButtonDown = 0x0201
		wmLButtonUp   = 0x0202
		mkLButton     = 0x0001
	)
	lparam := uintptr(uint64(uint16(pt.X)) | uint64(uint16(pt.Y))<<16)
	for _, m := range []struct {
		msg  uintptr
		wpar uintptr
	}{
		{wmMouseMove, 0},
		{wmLButtonDown, mkLButton},
		{wmLButtonUp, 0},
	} {
		if r, _, err := procPostMessage.Call(h, m.msg, m.wpar, lparam); r == 0 {
			return fmt.Errorf("PostMessage 0x%x to 0x%x failed: %v", m.msg, h, err)
		}
		time.Sleep(60 * time.Millisecond)
	}
	return nil
}

// WatchConsole subscribes to the page's own log through the DevTools protocol
// and prints every entry the renderer produces. A script that is refused, a
// request that fails, an exception in a handler - all of it arrives here with
// its text, which is the only channel that explains a page that renders but
// does not run.
func WatchConsole() error {
	if webview == nil {
		return errors.New("the window has no page to watch")
	}
	var rc unsafe.Pointer
	name := utf16("Log.entryAdded")
	if r := webview.call(wvDevToolsReceiver, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&rc))); r < 0 || rc == nil {
		return fmt.Errorf("could not get the Log.entryAdded receiver: 0x%x", uint32(r))
	}
	recv := &comPtr{p: rc}
	h := newHandler(iidDevToolsEvent, func(hr int32, args unsafe.Pointer) {
		if args == nil {
			return
		}
		a := &comPtr{p: args}
		var p *uint16
		if a.call(eventParameterAsJSON, uintptr(unsafe.Pointer(&p))) == 0 && p != nil {
			fmt.Println("console: " + utf16String(p))
		}
	})
	keepAlive(h)
	var token uint64
	if r := recv.call(recvAddEvent, uintptr(h.ptr()), uintptr(unsafe.Pointer(&token))); r < 0 {
		return fmt.Errorf("could not subscribe to Log.entryAdded: 0x%x", uint32(r))
	}
	// The domain has to be turned on, or the receiver never fires.
	if err := cdpCall("Log.enable", "{}"); err != nil {
		return fmt.Errorf("Log.enable: %w", err)
	}
	if err := cdpCall("Runtime.enable", "{}"); err != nil {
		fmt.Printf("window: Runtime.enable failed: %v\n", err)
	}
	return nil
}

// cdpCall asks the page's DevTools protocol to do something.
func cdpCall(method, params string) error {
	if webview == nil {
		return errors.New("no page")
	}
	done := make(chan error, 1)
	h := newHandler(iidCallCDPCompleted, func(hr int32, _ unsafe.Pointer) {
		if hr < 0 {
			done <- fmt.Errorf("0x%x", uint32(hr))
			return
		}
		done <- nil
	})
	keepAlive(h)
	m, p := utf16(method), utf16(params)
	if r := webview.call(wvCallCDP, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(p)), uintptr(h.ptr())); r < 0 {
		return fmt.Errorf("CallDevToolsProtocolMethod: 0x%x", uint32(r))
	}
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		return errors.New("the page did not answer the protocol call")
	}
}

// FindWindow looks for a visible top-level window whose title contains the text
// and whose executable contains the image name, and returns its rectangle. A
// task recorded on the glass has to know where the app it is recording actually
// is, and asking the system is the only way that does not guess.
func FindWindow(titlePart, imagePart string) (hwnd uintptr, x, y, w, h int, ok bool) {
	cb := syscall.NewCallback(func(win uintptr, _ uintptr) uintptr {
		vis, _, _ := procIsWindowVisible.Call(win)
		if vis == 0 {
			return 1
		}
		title := titleOf(win)
		if title == "" || !strings.Contains(strings.ToLower(title), strings.ToLower(titlePart)) {
			return 1
		}
		var pid uint32
		procGetWindowThreadPID.Call(win, uintptr(unsafe.Pointer(&pid)))
		if imagePart != "" && !strings.Contains(strings.ToLower(imageName(pid)), strings.ToLower(imagePart)) {
			return 1
		}
		var wr struct{ Left, Top, Right, Bottom int32 }
		procGetWindowRect.Call(win, uintptr(unsafe.Pointer(&wr)))
		hwnd = win
		x, y = int(wr.Left), int(wr.Top)
		w, h = int(wr.Right-wr.Left), int(wr.Bottom-wr.Top)
		ok = true
		return 0 // stop enumerating
	})
	procEnumWindows.Call(cb, 0)
	return
}

// IAccessible's own methods, after IUnknown (0-2) and IDispatch (3-6).
const (
	accName     = 10
	accLocation = 22
)

// msaaVariant is VARIANT, sixteen bytes, holding a child id.
type msaaVariant struct {
	VT  uint16
	R1  uint16
	R2  uint16
	R3  uint16
	Val uint64
}

// InitCOMForAccessibility prepares the calling thread for the accessibility
// API. It is apartment threaded because that is what most accessibility
// providers expect.
func InitCOMForAccessibility() {
	procCoInitializeEx.Call(0, 2) // COINIT_APARTMENTTHREADED
}

// ControlAt is the older tree's answer for a point: the name the control gives
// itself and where it says it is. It lives in access_windows.go with the newer
// tree's answer, and the recorder asks for both at once.
