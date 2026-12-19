import re

p = 'internal/window/window_windows.go'
s = open(p).read()

# --- new procs -------------------------------------------------------------
s = s.replace('''	procLoadLibrary = kernel32.NewProc("LoadLibraryW")
	procGetProcAddr = kernel32.NewProc("GetProcAddress")''','''	procLoadLibrary = kernel32.NewProc("LoadLibraryW")
	procGetProcAddr = kernel32.NewProc("GetProcAddress")
	procPostMessage  = user32.NewProc("PostMessageW")
	procGetModuleName = kernel32.NewProc("GetModuleFileNameW")''')

# --- constants -------------------------------------------------------------
s = s.replace('''// Options describe the window.''','''// wmAppInit is where WebView2 is created: after the message loop is running,
// so nothing that waits on the loop can deadlock the loop itself.
const wmAppInit = 0x8000 + 1

// Options describe the window.''')

# --- keep the options for the window procedure -----------------------------
s = s.replace('''	controller  *comPtr
	webview     *comPtr
	className   = "OnceoverWindow"''','''	controller  *comPtr
	webview     *comPtr
	className   = "OnceoverWindow"
	currentOpts Options''')

# --- Run: post the init message instead of calling it inline --------------
s = s.replace('''	// WebView2 comes up asynchronously; the message loop is already running by
	// the time its handlers fire.
	// Same thread as CoInitializeEx: the environment is created in this
	// apartment and completes asynchronously through the message loop below.
	startWebView(o)''','''	// WebView2 is created from a message, not from here: the loop has to be
	// pumping before anything can wait on it, and a first run that waited 45
	// seconds for an initialisation that never arrived is exactly the failure
	// this avoids.
	currentOpts = o
	procPostMessage.Call(hwnd, wmAppInit, 0, 0)''')

# --- wndProc: handle it ----------------------------------------------------
s = s.replace('''	switch msg {
	case 0x0005: // WM_SIZE''','''	switch msg {
	case wmAppInit:
		startWebView(currentOpts)
		return 0
	case 0x0005: // WM_SIZE''')

# --- startWebView: report every step, and check the runtime first ----------
s = s.replace('''func startWebView(o Options) {
	loader := syscall.NewLazyDLL("WebView2Loader.dll")
	if err := loader.Load(); err != nil {
		signalReady(fmt.Errorf("WebView2Loader.dll not found next to the app: %w", err))
		return
	}
	createEnv := loader.NewProc("CreateCoreWebView2EnvironmentWithOptions")
	if err := createEnv.Find(); err != nil {
		signalReady(fmt.Errorf("CreateCoreWebView2EnvironmentWithOptions missing: %w", err))
		return
	}
''','''func startWebView(o Options) {
	// Every step prints, because a window that never appears has to say where
	// it stopped rather than leaving a timeout to be interpreted.
	fmt.Println("window: creating the WebView2 environment")

	loader := syscall.NewLazyDLL("WebView2Loader.dll")
	if err := loader.Load(); err != nil {
		signalReady(fmt.Errorf("WebView2Loader.dll not found next to the app: %w", err))
		return
	}
	if path := modulePath(loader.Handle); path != "" {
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
			fmt.Printf("window: runtime missing (0x%x)\\n", uint32(hr))
			signalReady(fmt.Errorf("no WebView2 runtime installed on this machine (0x%x): install the Evergreen WebView2 Runtime", uint32(hr)))
			return
		}
	}
''')

s = s.replace('''	envHandler := newHandler(func(hr int32, env unsafe.Pointer) {
		if hr < 0 || env == nil {''','''	envHandler := newHandler(func(hr int32, env unsafe.Pointer) {
		fmt.Printf("window: environment callback hr=0x%x\\n", uint32(hr))
		if hr < 0 || env == nil {''')

s = s.replace('''		ctlHandler := newHandler(func(hr int32, ctl unsafe.Pointer) {
			if hr < 0 || ctl == nil {''','''		ctlHandler := newHandler(func(hr int32, ctl unsafe.Pointer) {
			fmt.Printf("window: controller callback hr=0x%x\\n", uint32(hr))
			if hr < 0 || ctl == nil {''')

s = s.replace('''	r, _, err := createEnv.Call(0, uintptr(unsafe.Pointer(userData)), 0, uintptr(envHandler.ptr()))
	if int32(r) < 0 {
		signalReady(fmt.Errorf("CreateCoreWebView2EnvironmentWithOptions: 0x%x (%v)", uint32(r), err))
	}''','''	r, _, err := createEnv.Call(0, uintptr(unsafe.Pointer(userData)), 0, uintptr(envHandler.ptr()))
	fmt.Printf("window: CreateCoreWebView2EnvironmentWithOptions returned 0x%x\\n", uint32(r))
	if int32(r) < 0 {
		signalReady(fmt.Errorf("CreateCoreWebView2EnvironmentWithOptions: 0x%x (%v)", uint32(r), err))
	}''')

s = s.replace('''			uri := utf16(o.URL)
			if r := webview.call(wvNavigate, uintptr(unsafe.Pointer(uri))); r < 0 {
				signalReady(fmt.Errorf("Navigate failed: 0x%x", uint32(r)))
				return
			}''','''			uri := utf16(o.URL)
			if r := webview.call(wvNavigate, uintptr(unsafe.Pointer(uri))); r < 0 {
				signalReady(fmt.Errorf("Navigate failed: 0x%x", uint32(r)))
				return
			}
			fmt.Println("window: navigated to " + o.URL)''')

# --- helpers ---------------------------------------------------------------
s = s.replace('''func utf16(s string) *uint16 {''','''// modulePath reports where a loaded DLL actually came from, which is the first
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

func utf16(s string) *uint16 {''')

open(p, 'w').write(s)
print("patched window")
