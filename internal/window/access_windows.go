//go:build windows

package window

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

// The accessibility interfaces, side by side.
//
// Two of them answer for the same control, and they are not the same answer.
// MSAA (oleacc, AccessibleObjectFromPoint) is the tree Windows has had since
// 1997 and it names classic Win32 controls. UI Automation
// (uiautomationcore, IUIAutomation::ElementFromPoint) is the newer tree, and it
// is the one WinUI, WPF and Chromium report to. A recorder that asks only the
// older tree is blind on a growing share of real applications, and blind in a
// way that looks fine: an unnamed click is indistinguishable from a control
// that has no name.
//
// The vtable indices below are counted from each interface's first method after
// IUnknown's three, in the order Microsoft's own headers declare them:
//
//	IUIAutomation         CompareElements, CompareRuntimeIds, GetRootElement,
//	                      ElementFromHandle, ElementFromPoint (slot 7)
//	IUIAutomationElement  SetFocus, GetRuntimeId, FindFirst, FindAll,
//	                      FindFirstBuildCache, FindAllBuildCache,
//	                      BuildUpdatedCache, GetCurrentPropertyValue (slot 10)
//
// and the property ids are the UIA_*PropertyId constants beside them:
// BoundingRectangle 30001, ControlType 30003, Name 30005, IsPassword 30019.
// Every one of those four facts is printed by a Windows run of `probe` before
// anything acts on it.
const (
	// IAccessible's own methods, after IUnknown (0-2) and IDispatch (3-6).
	accRole  = 13
	accState = 14

	// What Windows says about a control that holds text the person must not
	// see, and the role of a text control.
	roleSystemText       = 0x2A
	stateSystemProtected = 0x20000000

	uiaElementFromPoint        = 7
	uiaGetFocusedElement       = 8
	uiaGetCurrentPropertyValue = 10

	uiaBoundingRectangleProperty = 30001
	uiaControlTypeProperty       = 30003
	uiaNameProperty              = 30005
	uiaIsPasswordProperty        = 30019

	vtI4    = 3
	vtBSTR  = 8
	vtBool  = 11
	vtR8    = 5
	vtArray = 0x2000

	variantTrue = 0xFFFF

	coinitMultiThreaded = 0
	clsctxInprocServer  = 1
	// RPC_E_CHANGED_MODE: the thread was already in another apartment. It is
	// not a failure to ask again; the calls still work.
	rpcChangedMode = -2147417850
)

// The two objects that make UI Automation a client: the automation object and
// the interface it is created as. Taken from Microsoft's UIAutomationClient.idl.
const (
	clsidCUIAutomation = "{ff48dba4-60ef-4201-aa87-54103eef594e}"
	iidIUIAutomation   = "{30cbe57d-d9d0-452a-ab13-7ac5ac4825ee}"
)

// procCoCreateInstance is ole32's, declared here because only this file uses it.
var procCoCreateInstance = ole32.NewProc("CoCreateInstance")

// comVariant is VARIANT: 24 bytes on a 64-bit build. The union is read through
// Val, which is the first eight bytes of it - a pointer, an int, a bool or the
// head of a SAFEARRAY.
type comVariant struct {
	VT   uint16
	R1   uint16
	R2   uint16
	R3   uint16
	Val  uint64
	Val2 uint64
}

type safeArrayBound struct {
	Elements uint32
	Lower    int32
}

// safeArray is the head of a SAFEARRAY, which is all that is needed to read a
// one-dimensional array of doubles.
type safeArray struct {
	Dims     uint16
	Features uint16
	ElemSize uint32
	Locks    uint32
	Data     uintptr
	Bounds   [1]safeArrayBound
}

// msaaControl is what the older tree said about a point.
type msaaControl struct {
	name  string
	rect  [4]int
	role  int
	state int
	ok    bool
}

// uiaControl is what the newer tree said about the same point.
type uiaControl struct {
	name     string
	rect     [4]int
	ctype    int
	password bool
	seen     bool
	err      error
}

// Control is what the accessibility interfaces said about the control at a
// screen point. Both are asked, because each is blind where the other is not.
type Control struct {
	Name     string // the name to use: UI Automation's when it has one
	Rect     [4]int // x,y,w,h in screen pixels
	Password bool   // the control holds text the person must not see

	MSAAName  string
	MSAARole  int
	MSAAState int
	MSAAOK    bool

	UIAName string
	UIAType int
	UIASeen bool
	UIAErr  string
	// UIAPassword is what UI Automation alone said, kept apart from the merged
	// answer so a run can show which interface saw the state.
	UIAPassword bool
}

// Focused asks the newer tree about the control that has the keyboard focus,
// which is where text goes. ok is false when nothing answered, so a caller can
// fall back to the point under the pointer rather than trust a blank answer.
func Focused() (Control, bool) {
	u := inspectUIAFocused()
	if !u.seen || (u.name == "" && u.rect == [4]int{}) {
		return Control{}, false
	}
	return Control{
		Name:        u.name,
		Rect:        u.rect,
		Password:    u.password,
		UIAName:     u.name,
		UIAType:     u.ctype,
		UIASeen:     true,
		UIAPassword: u.password,
	}, true
}

// IsTextField reports whether either tree says this is a control a person types
// into, rather than a window, a pane or a document that happens to be under the
// pointer. It is the test that decides whether text may be recorded at all:
// anything else is withheld, because the cost of withholding a harmless value
// is a missing label, and the cost of recording a password cannot be undone.
func (c Control) IsTextField() bool {
	const uiaEdit = 50004 // UIA_EditControlTypeId
	return c.UIAType == uiaEdit || c.MSAARole == roleSystemText
}

// Inspect asks both interfaces about the control at a screen point. Each runs
// on its own thread: MSAA wants an apartment-threaded one, UI Automation a
// multi-threaded one, and one thread cannot be both.
func Inspect(x, y int) Control {
	msaaCh := make(chan msaaControl, 1)
	uiaCh := make(chan uiaControl, 1)
	go func() { msaaCh <- inspectMSAA(x, y) }()
	go func() { uiaCh <- inspectUIA(x, y) }()
	m := <-msaaCh
	u := <-uiaCh

	c := Control{
		MSAAName:  m.name,
		MSAARole:  m.role,
		MSAAState: m.state,
		MSAAOK:    m.ok,
		UIAName:   u.name,
		UIAType:   u.ctype,
		UIASeen:   u.seen,

		UIAPassword: u.password,
	}
	if u.err != nil {
		c.UIAErr = u.err.Error()
	}
	switch {
	case u.name != "":
		c.Name = u.name
	case m.name != "":
		c.Name = m.name
	}
	switch {
	case u.rect != [4]int{}:
		c.Rect = u.rect
	case m.rect != [4]int{}:
		c.Rect = m.rect
	}
	// Private if either tree says so, and the report says which one did. The
	// two report it differently - UI Automation's IsPassword, the older tree's
	// STATE_SYSTEM_PROTECTED - and a browser's field is drawn by its renderer,
	// so one of them may be silent where the other is not. A field is treated
	// as private on the first of them, because the failure on the other side -
	// a password in a guide, in plain text - is the one thing in this product
	// that shipping a fix cannot undo.
	c.Password = u.password || m.state&stateSystemProtected != 0
	return c
}

// inspectMSAA asks the older tree. The name is the control's own, and the
// shortcut column of a menu item is taken off where the name is read.
func inspectMSAA(x, y int) msaaControl {
	var out msaaControl
	InitCOMForAccessibility()
	packed := uintptr(uint64(uint32(x)) | uint64(uint32(y))<<32)
	var acc unsafe.Pointer
	child := msaaVariant{VT: 3} // VT_I4, CHILDID_SELF
	if r, _, _ := procAccessibleFromPoint.Call(packed, uintptr(unsafe.Pointer(&acc)), uintptr(unsafe.Pointer(&child))); int32(r) < 0 || acc == nil {
		return out
	}
	a := &comPtr{p: acc}
	defer a.release()

	var bstr uintptr
	if r := a.call(accName, uintptr(unsafe.Pointer(&child)), uintptr(unsafe.Pointer(&bstr))); int32(r) >= 0 && bstr != 0 {
		out.name = MenuLabel(strings.TrimSpace(utf16String((*uint16)(unsafe.Pointer(bstr)))))
		procSysFreeString.Call(bstr)
	}
	var role comVariant
	if r := a.call(accRole, uintptr(unsafe.Pointer(&child)), uintptr(unsafe.Pointer(&role))); int32(r) >= 0 && role.VT == vtI4 {
		out.role = int(int32(role.Val))
	}
	var state comVariant
	if r := a.call(accState, uintptr(unsafe.Pointer(&child)), uintptr(unsafe.Pointer(&state))); int32(r) >= 0 && state.VT == vtI4 {
		out.state = int(int32(state.Val))
	}
	var l, t, w, h int32
	if r := a.call(accLocation, uintptr(unsafe.Pointer(&l)), uintptr(unsafe.Pointer(&t)),
		uintptr(unsafe.Pointer(&w)), uintptr(unsafe.Pointer(&h)), uintptr(unsafe.Pointer(&child))); int32(r) >= 0 && w > 0 && h > 0 {
		out.rect = [4]int{int(l), int(t), int(w), int(h)}
	}
	out.ok = out.name != "" || out.rect != [4]int{}
	return out
}

// inspectUIA asks the newer tree. Every call crosses into another process, so
// it runs on its own locked thread in the multi-threaded apartment: an
// apartment-threaded caller that is not pumping messages can deadlock waiting
// for an answer it is itself blocking.
func inspectUIA(x, y int) uiaControl { return uiaLookup(x, y, false) }

// inspectUIAFocused asks the same question about the control that has the
// keyboard focus, which is the control text goes into. It is the honest target
// for typing: a person can tab into a field, or move the pointer away while
// they type, and the point under the cursor is then somewhere else entirely.
func inspectUIAFocused() uiaControl { return uiaLookup(0, 0, true) }

// uiaLookup is one UI Automation question: the element at a point, or the
// element with the focus. Every call crosses into another process, so it runs
// on its own locked thread in the multi-threaded apartment: an
// apartment-threaded caller that is not pumping messages can deadlock waiting
// for an answer it is itself blocking.
func uiaLookup(x, y int, focused bool) uiaControl {
	var out uiaControl
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	if hr, _, _ := procCoInitializeEx.Call(0, coinitMultiThreaded); int32(hr) < 0 && int32(hr) != rpcChangedMode {
		out.err = fmt.Errorf("CoInitializeEx: 0x%08x", uint32(hr))
		return out
	}

	var uia unsafe.Pointer
	clsid := guid(clsidCUIAutomation)
	iid := guid(iidIUIAutomation)
	if r, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(clsid)), 0,
		clsctxInprocServer, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&uia))); int32(r) < 0 || uia == nil {
		out.err = fmt.Errorf("CoCreateInstance(CUIAutomation): 0x%08x", uint32(r))
		return out
	}
	u := &comPtr{p: uia}
	defer u.release()

	var el unsafe.Pointer
	var r int32
	if focused {
		r = u.call(uiaGetFocusedElement, uintptr(unsafe.Pointer(&el)))
	} else {
		pt := uintptr(uint64(uint32(x)) | uint64(uint32(y))<<32)
		r = u.call(uiaElementFromPoint, pt, uintptr(unsafe.Pointer(&el)))
	}
	if r < 0 || el == nil {
		if focused {
			out.err = fmt.Errorf("GetFocusedElement: 0x%08x", uint32(r))
		} else {
			out.err = fmt.Errorf("ElementFromPoint: 0x%08x", uint32(r))
		}
		return out
	}
	e := &comPtr{p: el}
	defer e.release()

	out.seen = true
	out.name = uiaString(e, uiaNameProperty)
	if v := uiaProperty(e, uiaIsPasswordProperty); v.VT == vtBool {
		out.password = v.Val&0xFFFF == variantTrue
	}
	if v := uiaProperty(e, uiaControlTypeProperty); v.VT == vtI4 {
		out.ctype = int(int32(v.Val))
	}
	out.rect = uiaRect(e)
	return out
}

// uiaProperty reads one current property. A provider that does not support it
// answers VT_EMPTY, which is not an error and is read as "not said".
func uiaProperty(e *comPtr, id int) comVariant {
	var v comVariant
	if r := e.call(uiaGetCurrentPropertyValue, uintptr(id), uintptr(unsafe.Pointer(&v))); r < 0 {
		return comVariant{}
	}
	return v
}

// uiaString reads a string property and frees the BSTR the provider allocated.
func uiaString(e *comPtr, id int) string {
	v := uiaProperty(e, id)
	if v.VT != vtBSTR || v.Val == 0 {
		return ""
	}
	s := utf16String((*uint16)(unsafe.Pointer(uintptr(v.Val))))
	procSysFreeString.Call(uintptr(v.Val))
	return s
}

// uiaRect reads the bounding rectangle, which UI Automation reports as a
// one-dimensional array of four doubles: left, top, width, height.
func uiaRect(e *comPtr) [4]int {
	v := uiaProperty(e, uiaBoundingRectangleProperty)
	if v.VT != vtArray|vtR8 || v.Val == 0 {
		return [4]int{}
	}
	sa := (*safeArray)(unsafe.Pointer(uintptr(v.Val)))
	if sa.Data == 0 || sa.Bounds[0].Elements < 4 {
		return [4]int{}
	}
	d := (*[4]float64)(unsafe.Pointer(sa.Data))
	return [4]int{int(d[0]), int(d[1]), int(d[2]), int(d[3])}
}

// guid reads the canonical 8-4-4-4-12 form into the struct the COM calls take.
func guid(s string) *syscall.GUID {
	parts := strings.Split(strings.Trim(s, "{}"), "-")
	if len(parts) != 5 {
		return &syscall.GUID{}
	}
	d1, _ := strconv.ParseUint(parts[0], 16, 32)
	d2, _ := strconv.ParseUint(parts[1], 16, 16)
	d3, _ := strconv.ParseUint(parts[2], 16, 16)
	g := &syscall.GUID{Data1: uint32(d1), Data2: uint16(d2), Data3: uint16(d3)}
	for i := 0; i < 2 && i*2+2 <= len(parts[3]); i++ {
		v, _ := strconv.ParseUint(parts[3][i*2:i*2+2], 16, 8)
		g.Data4[i] = byte(v)
	}
	for i := 0; i < 6 && i*2+2 <= len(parts[4]); i++ {
		v, _ := strconv.ParseUint(parts[4][i*2:i*2+2], 16, 8)
		g.Data4[2+i] = byte(v)
	}
	return g
}
