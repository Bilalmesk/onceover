//go:build windows

package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Bilalmesk/onceover/internal/events"
	"github.com/Bilalmesk/onceover/internal/window"
)

// cmdUI is the app: the engine on loopback, and a real window hosting it.
//
// --smoke is for CI: it opens the window, waits for the page to load, prints
// what happened and exits. A hosted runner has no one to look at the window, so
// the exit code is the evidence: zero only when the window was created, WebView2
// initialised and the page actually loaded.
//
// --prove goes further, and it is the thing that matters: it asks the page
// where its Record button is, clicks it with a real mouse click on the glass,
// does a short task, clicks Stop, waits for the window's own build, and checks
// that a clip, a guide and a walkthrough came out. No command line is involved
// in any of it, because that is how the app will be used.
func cmdUI(args []string) {
	fs := flag.NewFlagSet("ui", flag.ExitOnError)
	dir := fs.String("dir", "takes", "directory holding takes")
	ui := fs.String("ui", "ui", "directory holding the window's page")
	smoke := fs.Int("smoke", 0, "close after N seconds and report what happened")
	prove := fs.Bool("prove", false, "record a task with a real click on Record, build, and check the outputs")
	width := fs.Int("width", 1280, "window width")
	height := fs.Int("height", 860, "window height")
	_ = fs.Parse(args)

	// Real pixels before anything is measured, so the window, its page and the
	// capture cannot disagree about where a point is.
	window.MakeDPIAware()

	url, srv, err := startEngine(*dir, *ui, "127.0.0.1:0")
	if err != nil {
		fatal("engine: " + err.Error())
	}
	defer srv.Close()

	ready := make(chan error, 1)
	// One profile per run. A shared profile lets a browser process from an
	// earlier run of the app outlive it, and a window of that run then sits
	// over this one's: a click at the right point lands in the wrong app.
	profile := filepath.Join(os.TempDir(), fmt.Sprintf("onceover-webview-%d", os.Getpid()))
	if err := os.MkdirAll(profile, 0o755); err != nil {
		fatal(err.Error())
	}

	if *smoke > 0 || *prove {
		go func() {
			select {
			case err := <-ready:
				if err != nil {
					fmt.Printf("FAIL: window: %v\n", err)
					os.Exit(1)
				}
				fmt.Println("window: created, WebView2 initialised, page loaded")
				if *prove {
					if err := proveFlow(url, *dir); err != nil {
						fmt.Printf("FAIL: %v\n", err)
						os.Exit(1)
					}
					fmt.Println("PASS: a task recorded and built from the app's own window")
					window.Close()
					return
				}
				time.Sleep(time.Duration(*smoke) * time.Second)
				fmt.Println("PASS: window opened and stayed open")
				// Close the way a person would, and let the message loop
				// finish: exiting from here would leave WebView2 to tear
				// itself down during process exit.
				window.Close()
			case <-time.After(45 * time.Second):
				fmt.Println("FAIL: window: the page did not finish loading within 45s")
				os.Exit(1)
			}
		}()
	}

	defer func() { _ = os.RemoveAll(profile) }()

	err = window.Run(window.Options{
		Title: "Onceover", URL: url,
		Width: *width, Height: *height, UserData: profile, Ready: ready,
		EarlyScript: earlyScript,
	})
	if err != nil {
		fatal("window: " + err.Error())
	}
	if *smoke > 0 || *prove {
		fmt.Println("PASS: window closed cleanly")
	}
}

// earlyScript is installed by WebView2 before any of the page's own scripts
// run, on every navigation. The page cannot be trusted to report its own death:
// a script that fails to parse throws before anything of its own is listening,
// and an unhandled promise rejection is invisible to window.onerror. This runs
// first, so it hears both, and it says so to the engine.
const earlyScript = `
(function () {
  function token() {
    try { return new URLSearchParams(location.search).get('token') || ''; } catch (e) { return ''; }
  }
  function post(kind, msg) {
    try {
      var t = token();
      if (!t) return;
      fetch('/api/uierr?token=' + encodeURIComponent(t), {
        method: 'POST', body: kind + ': ' + String(msg)
      }).catch(function () {});
    } catch (e) {}
  }
  window.addEventListener('error', function (e) {
    post('error', (e.message || 'error') + ' at ' + (e.filename || '') + ':' + (e.lineno || 0));
  });
  window.addEventListener('unhandledrejection', function (e) {
    post('rejection', (e.reason && e.reason.message) || e.reason);
  });
  var counts = {pointerdown: 0, mousedown: 0, click: 0};
  ['pointerdown', 'mousedown', 'click'].forEach(function (t) {
    document.addEventListener(t, function () { counts[t]++; }, true);
  });
  window.__ocCounts = function () { return JSON.stringify(counts); };
  var ce = console.error;
  console.error = function () {
    try { post('console.error', Array.prototype.join.call(arguments, ' ')); } catch (e) {}
    if (ce) ce.apply(console, arguments);
  };
})();
`

// proveFlow drives the app the way a person would: one real mouse click on the
// Record button the page has told us about, a short task, one more click to
// stop, then the window's own build. It reports what it saw at each step so a
// failure names the step rather than the last one that was attempted.
func proveFlow(url, dir string) error {
	base := url
	if i := strings.Index(base, "?"); i >= 0 {
		base = base[:i]
	}
	base = strings.TrimSuffix(base, "/")
	tok := ""
	if i := strings.Index(url, "token="); i >= 0 {
		tok = url[i+len("token="):]
	}
	if tok == "" {
		return errors.New("the engine's url has no token")
	}

	// What else is on the desktop, and whose it is. A stale copy of this app
	// sitting over the point is invisible from inside the app and turns a click
	// into a mystery; this makes it a line in the log.
	for _, filter := range []string{"onceover", "msedgewebview2"} {
		wins := window.TopWindows(filter)
		fmt.Printf("prove: windows of %q: %d\n", filter, len(wins))
		for _, w := range wins {
			fmt.Println("prove:   " + w)
		}
	}

	// Ask the page what it is, rather than waiting for it to volunteer
	// anything. Three facts settle what a silent page cannot: where it thinks
	// it is, whether it has a body, and whether the button exists.
	for _, q := range []struct{ name, js string }{
		{"href", "location.href"},
		{"readyState", "document.readyState"},
		{"bodyLength", "document.body ? document.body.innerHTML.length : -1"},
		{"recordButton", "!!document.querySelector('.rec')"},
		{"scripts", "document.scripts ? document.scripts.length : -1"},
	} {
		out, err := window.Eval(q.js, 5*time.Second)
		if err != nil {
			fmt.Printf("prove: page %s: no answer (%v)\n", q.name, err)
			continue
		}
		fmt.Printf("prove: page %s = %s\n", q.name, out)
	}

	pos, err := rectFromPage()
	if err != nil {
		// The page's own reports are the fallback: the app posts its button's
		// rectangle, and that may arrive a moment after the load.
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) && pos == nil {
			if p, code, err := apiGet(base, tok, "/api/uipos"); err == nil && code == 200 {
				var raw struct{ X, Y, W, H float64 }
				if json.Unmarshal(p, &raw) == nil && raw.W > 0 && raw.H > 0 {
					pos = &uiPos{raw.X, raw.Y, raw.W, raw.H}
				}
			}
			if pos == nil {
				time.Sleep(500 * time.Millisecond)
			}
		}
		if pos == nil {
			dumpEngineLog(base, tok)
			return fmt.Errorf("nothing could find the Record button: %v", err)
		}
	}
	fmt.Printf("prove: the page puts Record at %.0f,%.0f (%.0fx%.0f)\n", pos.X, pos.Y, pos.W, pos.H)

	clickRecord := func(what string) error {
		// Ask again each time: the button widens when it says Stop 12s, and a
		// click placed from the old rectangle would land beside it.
		if p, err := rectFromPage(); err == nil {
			pos = p
		}
		// A click that goes to the wrong window looks exactly like a click that
		// misses a button. Everything below is about which window receives it:
		// where the pointer actually is, which window is under it, and which
		// one holds the focus.
		g, ok := window.PageRect()
		if !ok {
			return errors.New("the window cannot say where it is on screen")
		}
		cssX := pos.X + pos.W/2
		cssY := pos.Y + pos.H/2
		x := g.OriginX + int(cssX*g.Scale)
		y := g.OriginY + int(cssY*g.Scale)
		fmt.Printf("prove: window %v, client %v, client origin %d,%d, dpi %d, scale %.2f\n",
			g.Window, g.Client, g.OriginX, g.OriginY, g.DPI, g.Scale)
		fmt.Printf("prove: the button's centre is %.1f,%.1f in the page, which is %d,%d on screen\n", cssX, cssY, x, y)
		inside := x >= g.OriginX && y >= g.OriginY && x < g.OriginX+g.Client[2] && y < g.OriginY+g.Client[3]
		fmt.Printf("prove: that point is inside the client area: %v\n", inside)

		for _, w := range window.OurWindows() {
			fmt.Println("prove: " + w)
		}
		fr := window.FocusPageNow()
		fmt.Printf("prove: foreground=%v active=0x%x focus=0x%x child=0x%x focusOnPage=%v setFocusOK=%v setFocusErr=%d\n",
			fr.Foreground, fr.Active, fr.Focus, fr.Child, fr.OnPage, fr.SetFocusOK, fr.SetFocusErr)

		under, class, title, pid, image := window.WindowUnder(x, y)
		fmt.Printf("prove: the window under %d,%d is 0x%x %s %q pid %d (%s), ours is pid %d\n",
			x, y, under, class, title, pid, image, os.Getpid())
		if !window.IsOurWindow(under) {
			// Something is in front of the app. Put ours above everything, move
			// it to a corner nothing else was left in, and look again rather
			// than clicking into a window we do not own.
			fmt.Println("prove: that is not our window; moving ours to the corner and putting it on top")
			window.MoveTo(0, 0, g.Window[2], g.Window[3])
			window.SetTopmost(true)
			time.Sleep(500 * time.Millisecond)
			window.FocusPageNow()
			if ng, ok := window.PageRect(); ok {
				g = ng
				x = g.OriginX + int(cssX*g.Scale)
				y = g.OriginY + int(cssY*g.Scale)
			}
			under, class, title, pid, image = window.WindowUnder(x, y)
			fmt.Printf("prove: now the window under %d,%d is 0x%x %s %q pid %d (%s)\n", x, y, under, class, title, pid, image)
			if !window.IsOurWindow(under) {
				// Clicking into another process reports "the click missed" when
				// the truth is "the click hit something else". Refuse, and say
				// what it hit.
				return fmt.Errorf("the click would land in another window: 0x%x %s %q in pid %d (%s), not ours", under, class, title, pid, image)
			}
		}

		fmt.Printf("prove: before the click, the page has %s there, hasFocus=%s, pointers=%s\n",
			pageElementAt(cssX, cssY), pageHasFocus(), pagePointerCounts())
		cx, cy, _ := window.CursorPos()
		fmt.Printf("prove: the pointer is at %d,%d before the click\n", cx, cy)
		events.ClickScreen(x, y)
		time.Sleep(500 * time.Millisecond)
		cx, cy, _ = window.CursorPos()
		fmt.Printf("prove: the pointer is at %d,%d after the click\n", cx, cy)
		after, aclass, _, apid, aimg := window.WindowUnder(cx, cy)
		fmt.Printf("prove: after the click the window under the pointer is 0x%x %s pid %d (%s)\n", after, aclass, apid, aimg)
		fmt.Printf("prove: after the click, the page has %s there, hasFocus=%s, pointers=%s\n",
			pageElementAt(cssX, cssY), pageHasFocus(), pagePointerCounts())
		return nil
	}

	if err := clickRecord("record"); err != nil {
		return err
	}
	if !waitFor(base, tok, 20*time.Second, func(s status) bool { return s.Recording }) {
		dumpEngineLog(base, tok)
		return errors.New("the click on Record did not start a recording")
	}
	fmt.Println("prove: recording started by the click")

	// A short task, done with real input so there is something to record: two
	// clicks inside the window and a few typed characters.
	ox, oy, _, ok := window.ClientOrigin()
	if !ok {
		return errors.New("the window cannot say where it is on screen")
	}
	time.Sleep(1200 * time.Millisecond)
	events.ClickScreen(ox+180, oy+220)
	time.Sleep(350 * time.Millisecond)
	events.ClickScreen(ox+320, oy+260)
	time.Sleep(350 * time.Millisecond)
	for _, vk := range []uint32{0x49, 0x4E, 0x56, 0x20, 0x34, 0x38, 0x32, 0x31} {
		events.SyntheticType(vk)
		time.Sleep(70 * time.Millisecond)
	}
	time.Sleep(900 * time.Millisecond)

	if err := clickRecord("stop"); err != nil {
		return err
	}
	if !waitFor(base, tok, 30*time.Second, func(s status) bool { return !s.Recording && s.Take != "" }) {
		return errors.New("the second click did not stop the recording")
	}
	fmt.Println("prove: recording stopped by the click, the window is building")

	// The window starts the build itself, from its own click handler. Watch the
	// engine it owns, and report the stage it is in rather than a spinner.
	lastStage := ""
	buildDeadline := time.Now().Add(300 * time.Second)
	for {
		s, _, err := getStatus(base, tok)
		if err != nil {
			return fmt.Errorf("asking the engine how the build is going: %w", err)
		}
		if s.Stage != lastStage {
			if s.Total > 0 {
				fmt.Printf("build: %s %d/%d\n", s.Stage, s.Done, s.Total)
			} else {
				fmt.Printf("build: %s\n", s.Stage)
			}
			lastStage = s.Stage
		}
		if !s.Building {
			if s.Error != "" {
				return fmt.Errorf("the build failed: %s", s.Error)
			}
			break
		}
		if time.Now().After(buildDeadline) {
			return fmt.Errorf("the build did not finish in 300s, last stage: %s", s.Stage)
		}
		time.Sleep(500 * time.Millisecond)
	}
	if lastStage != "done" {
		return fmt.Errorf("the build stopped at stage %q without an error", lastStage)
	}

	take := ""
	if s, _, err := getStatus(base, tok); err == nil {
		take = s.Take
	}
	if take == "" {
		return errors.New("the build finished but the engine does not know the take's name")
	}
	out := filepath.Join(dir, take, "out")
	clip := fileSize(filepath.Join(out, "clip.mp4"))
	if clip < 20000 {
		return fmt.Errorf("the clip is only %d bytes", clip)
	}
	guide := fileSize(filepath.Join(out, "guide.html"))
	if guide < 2000 {
		return fmt.Errorf("the guide is only %d bytes", guide)
	}
	demo := fileSize(filepath.Join(out, "demo.html"))
	if demo < 2000 {
		return fmt.Errorf("the walkthrough is only %d bytes", demo)
	}
	steps := 0
	if b, err := os.ReadFile(filepath.Join(out, "steps.json")); err == nil {
		var list []any
		if json.Unmarshal(b, &list) == nil {
			steps = len(list)
		}
	}
	if steps == 0 {
		return errors.New("the guide has no steps")
	}
	fmt.Printf("prove: take %s: clip %d bytes, guide %d bytes (%d steps), walkthrough %d bytes\n",
		take, clip, guide, steps, demo)
	return nil
}

// pageElementAt asks the page what it has at a point in its own pixels. If it
// is not the Record button, the conversion from page pixels to screen pixels is
// wrong, and this says so before the click is blamed.
func pageElementAt(x, y float64) string {
	js := fmt.Sprintf("(function(){var e=document.elementFromPoint(%g,%g);return e?(e.className||e.tagName||'?'):'nothing';})()", x, y)
	out, err := window.Eval(js, 5*time.Second)
	if err != nil {
		return "(no answer: " + err.Error() + ")"
	}
	return out
}

// pagePointerCounts is what the page has seen arrive: pointer and mouse
// events, counted in the capture phase. If the count moves and nothing else
// happens, the page's own handler is broken; if it does not move, the input
// never reached the page at all.
func pagePointerCounts() string {
	out, err := window.Eval("window.__ocCounts ? window.__ocCounts() : 'no counter'", 5*time.Second)
	if err != nil {
		return "(no answer: " + err.Error() + ")"
	}
	return out
}

// pageHasFocus says whether the page believes it has the keyboard focus.
func pageHasFocus() string {
	out, err := window.Eval("document.hasFocus()", 5*time.Second)
	if err != nil {
		return "(no answer: " + err.Error() + ")"
	}
	return out
}

// rectFromPage asks the page where its Record button is, in its own pixels.
func rectFromPage() (*uiPos, error) {
	const js = `(function () {
  var el = document.querySelector('.rec');
  if (!el) return '';
  var b = el.getBoundingClientRect();
  return JSON.stringify({x: b.x, y: b.y, w: b.width, h: b.height});
})()`
	out, err := window.Eval(js, 5*time.Second)
	if err != nil {
		return nil, err
	}
	var inner string
	if json.Unmarshal([]byte(out), &inner) != nil {
		inner = strings.Trim(out, `"`)
	}
	if inner == "" {
		return nil, errors.New("the page has no Record button")
	}
	var p struct{ X, Y, W, H float64 }
	if err := json.Unmarshal([]byte(inner), &p); err != nil {
		return nil, fmt.Errorf("the page's answer was not a rectangle: %s", inner)
	}
	if p.W <= 0 || p.H <= 0 {
		return nil, errors.New("the page's Record button has no size")
	}
	return &uiPos{p.X, p.Y, p.W, p.H}, nil
}

type uiPos struct{ X, Y, W, H float64 }

type status struct {
	Recording bool    `json:"recording"`
	Building  bool    `json:"building"`
	Stage     string  `json:"stage"`
	Done      int     `json:"done"`
	Total     int     `json:"total"`
	Take      string  `json:"take"`
	Error     string  `json:"error"`
	Seconds   float64 `json:"seconds"`
}

func apiGet(base, tok, path string) (json.RawMessage, int, error) {
	c := &http.Client{Timeout: 15 * time.Second}
	r, err := c.Get(base + path + "?token=" + tok)
	if err != nil {
		return nil, 0, err
	}
	defer r.Body.Close()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, r.StatusCode, err
	}
	return json.RawMessage(b), r.StatusCode, nil
}

func getStatus(base, tok string) (status, int, error) {
	var s status
	b, code, err := apiGet(base, tok, "/api/status")
	if err != nil {
		return s, code, err
	}
	err = json.Unmarshal(b, &s)
	return s, code, err
}

func waitFor(base, tok string, within time.Duration, ok func(status) bool) bool {
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if s, _, err := getStatus(base, tok); err == nil && ok(s) {
			return true
		}
		time.Sleep(400 * time.Millisecond)
	}
	return false
}

func fileSize(p string) int64 {
	fi, err := os.Stat(p)
	if err != nil {
		return 0
	}
	return fi.Size()
}

// dumpEngineLog prints what the page asked the engine for and what the page
// said about itself. Without this, a page that never runs looks exactly like a
// click that missed.
func dumpEngineLog(base, tok string) {
	b, code, err := apiGet(base, tok, "/api/log")
	if err != nil || code != 200 {
		fmt.Printf("prove: could not read the engine's log (%v, status %d)\n", err, code)
		return
	}
	var out struct {
		Requests  []string `json:"requests"`
		PageError string   `json:"pageError"`
	}
	if json.Unmarshal(b, &out) != nil {
		fmt.Println("prove: the engine's log was not readable")
		return
	}
	fmt.Println("prove: what the page asked for:")
	for _, line := range out.Requests {
		fmt.Println("  " + line)
	}
	if out.PageError != "" {
		fmt.Println("prove: the page reported: " + out.PageError)
	} else {
		fmt.Println("prove: the page reported no errors of its own")
	}
}
