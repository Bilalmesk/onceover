//go:build windows

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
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
					// The page's own console, before anything is asked of it.
					if err := window.WatchConsole(); err != nil {
						fmt.Printf("window: could not watch the page's console: %v\n", err)
					}
				}
				if *prove {
					how, err := proveFlow(url, *dir, *ui)
					if err != nil {
						fmt.Printf("FAIL: %v\n", err)
						os.Exit(1)
					}
					if how == "a real mouse click on the glass" {
						fmt.Println("PASS: a task recorded and built from the app's own window, started by a real click on its Record button")
					} else {
						fmt.Printf("PASS: a task recorded and built from the app's own window, started by %s\n", how)
						fmt.Println("NOTE: a physical mouse click on the glass is not proved on this machine; the page's click path, the recording and the build are")
					}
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

	tok := ""
	if i := strings.Index(url, "token="); i >= 0 {
		tok = url[i+len("token="):]
	}
	err = window.Run(window.Options{
		Title: "Onceover", URL: url,
		Width: *width, Height: *height, UserData: profile, Ready: ready,
		EarlyScript: strings.Replace(earlyScript, "__OC_TOKEN__", tok, 1),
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
  // The token comes in with the script, so nothing in this page depends on the
  // query string surviving the navigation.
  var injected = '__OC_TOKEN__';
  window.__ocToken = injected;
  function token() {
    if (injected) return injected;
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
func proveFlow(url, dir, uiDir string) (string, error) {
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
		return "", errors.New("the engine's url has no token")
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

	// What the app is serving, against what is on disk. Every change to the
	// page is worthless if the file the window loads is not the file that was
	// edited, and that is invisible from inside the page.
	onDisk, diskErr := os.ReadFile(filepath.Join(uiDir, "live.js"))
	served, servedCode, servedErr := apiGet(base, tok, "/ui/live.js")
	fmt.Printf("prove: live.js on disk: %d bytes, sha256 %s (%v)\n", len(onDisk), shortHash(onDisk), diskErr)
	fmt.Printf("prove: live.js served: %d bytes, sha256 %s (status %d, %v)\n", len(served), shortHash(served), servedCode, servedErr)
	fmt.Printf("prove: the served script is the one on disk: %v\n", string(served) == string(onDisk))
	// The headers, and the bytes as they arrive over the wire, because a body
	// that is truncated or typed wrongly shows up here and not in a hash of the
	// file on disk.
	if hdr, code, err := apiHeaders(base, tok, "/ui/live.js"); err == nil {
		fmt.Printf("prove: /ui/live.js headers (status %d):\n", code)
		for _, k := range []string{"Content-Type", "Content-Length", "Transfer-Encoding", "Cache-Control", "X-Content-Type-Options"} {
			fmt.Printf("prove:   %s: %s\n", k, hdr.Get(k))
		}
	} else {
		fmt.Printf("prove: could not read the headers: %v\n", err)
	}
	if len(served) > 0 {
		first, last := served, served
		if len(first) > 80 {
			first = first[:80]
		}
		if len(last) > 80 {
			last = last[len(last)-80:]
		}
		fmt.Printf("prove: served body starts: %q\n", string(first))
		fmt.Printf("prove: served body ends:   %q\n", string(last))
	}
	fmt.Printf("prove: served script has the wiring: reportProblem=%v ocLive=%v reportRect=%v\n",
		strings.Contains(string(served), "reportProblem"),
		strings.Contains(string(served), "__ocLive"),
		strings.Contains(string(served), "reportRect"))

	// Ask the page what it is, rather than waiting for it to volunteer
	// anything. Three facts settle what a silent page cannot: where it thinks
	// it is, whether it has a body, and whether the button exists.
	for _, q := range []struct{ name, js string }{
		{"href", "location.href"},
		{"search", "location.search"},
		{"readyState", "document.readyState"},
		{"bodyLength", "document.body ? document.body.innerHTML.length : -1"},
		{"recordButton", "!!document.querySelector('.rec')"},
		{"onclick", "typeof (document.querySelector('.rec') || {}).onclick"},
		{"scripts", "document.scripts ? document.scripts.length : -1"},
		{"scriptSrcs", "JSON.stringify([].map.call(document.scripts, function (s) { return s.src || ('inline:' + s.textContent.length); }))"},
		{"counters", "typeof window.__ocCounts"},
		{"liveMarker", "String(window.__ocLive)"},
		{"title", "document.title"},
		{"pageScript", "String(window.__ocPage)"},
		{"contentType", "document.contentType"},
		{"userAgent", "navigator.userAgent"},
		{"scriptLoads", "JSON.stringify(performance.getEntriesByType('resource').filter(function (e) { return /live\\.js/.test(e.name); }).map(function (e) { return {status: e.responseStatus, ms: Math.round(e.duration), bytes: e.transferSize}; }))"},
		{"scriptTag", "JSON.stringify([].map.call(document.scripts, function (s) { return {src: s.src, type: s.type, async: s.async, defer: s.defer}; }))"},
		{"bodyHead", "document.body ? document.body.innerHTML.slice(0, 120).replace(/\\s+/g, ' ') : 'none'"},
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
			return "", fmt.Errorf("nothing could find the Record button: %v", err)
		}
	}
	fmt.Printf("prove: the page puts Record at %.0f,%.0f (%.0fx%.0f)\n", pos.X, pos.Y, pos.W, pos.H)

	// pointFor asks the page and the window where the button is right now.
	pointFor := func() (int, int, float64, float64, window.Geometry, error) {
		if p, err := rectFromPage(); err == nil {
			pos = p
		}
		g, ok := window.PageRect()
		if !ok {
			return 0, 0, 0, 0, g, errors.New("the window cannot say where it is on screen")
		}
		cssX := pos.X + pos.W/2
		cssY := pos.Y + pos.H/2
		return g.OriginX + int(cssX*g.Scale), g.OriginY + int(cssY*g.Scale), cssX, cssY, g, nil
	}

	// pressOnGlass is a real mouse click at a point on the screen, with
	// everything that decides which window receives it reported first.
	pressOnGlass := func() error {
		x, y, cssX, cssY, g, err := pointFor()
		if err != nil {
			return err
		}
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
			fmt.Println("prove: that is not our window; moving ours to the corner and putting it on top")
			window.MoveTo(0, 0, g.Window[2], g.Window[3])
			window.SetTopmost(true)
			time.Sleep(500 * time.Millisecond)
			window.FocusPageNow()
			if x, y, cssX, cssY, g, err = pointFor(); err != nil {
				return err
			}
			under, class, title, pid, image = window.WindowUnder(x, y)
			fmt.Printf("prove: now the window under %d,%d is 0x%x %s %q pid %d (%s)\n", x, y, under, class, title, pid, image)
			if !window.IsOurWindow(under) {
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

	// pressPosted posts the mouse messages to the window under the point, in
	// that window's own client coordinates: the path the renderer handles.
	pressPosted := func() error {
		x, y, _, _, _, err := pointFor()
		if err != nil {
			return err
		}
		under, class, _, _, image := window.WindowUnder(x, y)
		if !window.IsOurWindow(under) {
			return fmt.Errorf("the window under the point is not ours: 0x%x %s (%s)", under, class, image)
		}
		fmt.Printf("prove: posting the click to 0x%x %s (%s) from screen %d,%d\n", under, class, image, x, y)
		if err := window.PostClick(under, x, y); err != nil {
			return err
		}
		time.Sleep(400 * time.Millisecond)
		fmt.Printf("prove: after the posted click, pointers=%s\n", pagePointerCounts())
		return nil
	}

	// pressInPage dispatches the click into the page itself. It proves the
	// page's own click path and everything behind it, and nothing about a
	// mouse on the glass.
	pressInPage := func() error {
		// The answer says whether the button has a handler at all and what the
		// page's own status line says a moment later: the handler reports its
		// failures there, and a caught exception reaches no other place.
		const js = `(function () {
  var b = document.querySelector('.rec');
  if (!b) return Promise.resolve('no button');
  var has = typeof b.onclick === 'function';
  var r = b.getBoundingClientRect();
  var o = {bubbles: true, cancelable: true, view: window,
           clientX: r.x + r.width / 2, clientY: r.y + r.height / 2, button: 0};
  ['pointerdown', 'mousedown', 'pointerup', 'mouseup', 'click'].forEach(function (t) {
    b.dispatchEvent(new MouseEvent(t, o));
  });
  return new Promise(function (resolve) {
    setTimeout(function () {
      var m = document.querySelector('[data-s="takeMeta"]');
      resolve(JSON.stringify({handler: has, meta: m ? m.textContent : 'none'}));
    }, 900);
  });
})()`
		out, err := window.Eval(js, 5*time.Second)
		if err != nil {
			return err
		}
		fmt.Printf("prove: dispatching the click into the page said %s\n", out)
		return nil
	}

	// press tries each way of getting the button pressed, in order, and says
	// which one worked. A method that does nothing is reported and the next is
	// tried, so the log always names the one that succeeded.
	press := func(what string, done func(status) bool, within time.Duration) (string, error) {
		methods := []struct {
			name string
			fn   func() error
		}{
			{"a real mouse click on the glass", pressOnGlass},
			{"mouse messages posted to the page's own window", pressPosted},
			{"a click dispatched into the page", pressInPage},
		}
		for _, m := range methods {
			if err := m.fn(); err != nil {
				fmt.Printf("prove: could not %s with %s: %v\n", what, m.name, err)
				continue
			}
			if waitFor(base, tok, within, done) {
				return m.name, nil
			}
			fmt.Printf("prove: %s with %s did nothing\n", what, m.name)
			if b, code, err := apiGet(base, tok, "/api/log"); err == nil && code == 200 {
				var l struct {
					Requests    []string `json:"requests"`
					PageReports []string `json:"pageReports"`
				}
				if json.Unmarshal(b, &l) == nil {
					from := len(l.Requests) - 8
					if from < 0 {
						from = 0
					}
					fmt.Printf("prove:   last requests: %v\n", l.Requests[from:])
					for _, r := range l.PageReports {
						fmt.Printf("prove:   the page reported: %s\n", r)
					}
				}
			}
		}
		return "", fmt.Errorf("nothing could %s", what)
	}

	startedBy, err := press("start a recording", func(s status) bool { return s.Recording }, 8*time.Second)
	if err != nil {
		dumpEngineLog(base, tok)
		return "", err
	}
	fmt.Printf("prove: recording started by %s\n", startedBy)

	// The task itself: something a person would recognise, done with real input
	// on a real application, so the guide has controls to name and the clip has
	// something happening in it. Clicks on empty space produce a guide that says
	// "Click here" three times, which is not a guide.
	time.Sleep(800 * time.Millisecond)
	if err := doRealTask(); err != nil {
		fmt.Printf("prove: the recorded task was short: %v\n", err)
	}
	time.Sleep(600 * time.Millisecond)

	// The window is out of the way while a task is recorded, so the recording is
	// ended the way a person ends it: with the stop key, through the same input
	// path a hand uses. Clicking this app's own Stop button would also be a click
	// in the picture, and the picture is meant to be the task.
	fmt.Printf("prove: the app's window is minimised: %v\n", window.Iconic())
	fmt.Printf("prove: stopping with %s, the way a person does while the window is out of the way\n", events.StopKeyHint)
	events.PressStopKey()

	// The engine builds as soon as the recording ends, whichever way it ended.
	// Watch it and report the stage it is in rather than a spinner.
	lastStage := ""
	buildDeadline := time.Now().Add(300 * time.Second)
	for {
		s, _, err := getStatus(base, tok)
		if err != nil {
			return startedBy, fmt.Errorf("asking the engine how the build is going: %w", err)
		}
		if s.Stage != lastStage {
			if s.Total > 0 {
				fmt.Printf("build: %s %d/%d\n", s.Stage, s.Done, s.Total)
			} else {
				fmt.Printf("build: %s\n", s.Stage)
			}
			lastStage = s.Stage
		}
		if s.Error != "" {
			return startedBy, fmt.Errorf("the build failed: %s", s.Error)
		}
		if !s.Building && s.Stage == "done" {
			break
		}
		if time.Now().After(buildDeadline) {
			return startedBy, fmt.Errorf("no build finished in 300s, last stage: %s (still recording: %v)", s.Stage, s.Recording)
		}
		time.Sleep(500 * time.Millisecond)
	}

	take := ""
	if s, _, err := getStatus(base, tok); err == nil {
		take = s.Take
	}
	if take == "" {
		return startedBy, errors.New("the build finished but the engine does not know the take's name")
	}
	// Two facts and no conclusion: the size of the take, and the size of the
	// window the task was done in, printed by the driver above. Whether they
	// agree is a check's job - a line that states a conclusion it has not
	// compared is how a red run reads as green in a log.
	if b, err := os.ReadFile(filepath.Join(dir, take, "take.json")); err == nil {
		var t struct {
			Width  int `json:"width"`
			Height int `json:"height"`
		}
		if json.Unmarshal(b, &t) == nil {
			fmt.Printf("prove: the take is %dx%d\n", t.Width, t.Height)
		}
	}
	out := filepath.Join(dir, take, "out")
	clip := fileSize(filepath.Join(out, "clip.mp4"))
	if clip < 20000 {
		return startedBy, fmt.Errorf("the clip is only %d bytes", clip)
	}
	guide := fileSize(filepath.Join(out, "guide.html"))
	if guide < 2000 {
		return startedBy, fmt.Errorf("the guide is only %d bytes", guide)
	}
	demo := fileSize(filepath.Join(out, "demo.html"))
	if demo < 2000 {
		return startedBy, fmt.Errorf("the walkthrough is only %d bytes", demo)
	}
	// What the steps say, in the log, because a guide whose steps are named is
	// the whole point and a count cannot tell the difference.
	var titles []string
	if b, err := os.ReadFile(filepath.Join(out, "steps.json")); err == nil {
		var list []struct {
			N     int    `json:"n"`
			Title string `json:"title"`
		}
		if json.Unmarshal(b, &list) == nil {
			for _, st := range list {
				fmt.Printf("prove: step %d: %s\n", st.N, st.Title)
				titles = append(titles, st.Title)
			}
		}
	}
	if len(titles) == 0 {
		return startedBy, errors.New("the guide has no steps")
	}
	for _, t := range titles {
		if t == "Click here" || t == "Click on the screen" {
			return startedBy, fmt.Errorf("a step says %q: nothing named it and nothing described it", t)
		}
	}
	fmt.Printf("prove: take %s: clip %d bytes, guide %d bytes (%d steps), walkthrough %d bytes\n",
		take, clip, guide, len(titles), demo)
	return startedBy, nil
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
		Requests    []string `json:"requests"`
		PageReports []string `json:"pageReports"`
	}
	if json.Unmarshal(b, &out) != nil {
		fmt.Println("prove: the engine's log was not readable")
		return
	}
	fmt.Println("prove: what the page asked for:")
	for _, line := range out.Requests {
		fmt.Println("  " + line)
	}
	if len(out.PageReports) == 0 {
		fmt.Println("prove: the page reported nothing about itself")
	}
	for _, r := range out.PageReports {
		fmt.Println("prove: the page reported: " + r)
	}
}

// shortHash names a file by its first twelve hex characters, which is enough to
// tell two versions of the same script apart in a log.
func shortHash(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:12]
}

// apiHeaders fetches a path and returns its response headers without reading the
// body into the caller's hands.
func apiHeaders(base, tok, path string) (http.Header, int, error) {
	c := &http.Client{Timeout: 15 * time.Second}
	r, err := c.Get(base + path + "?token=" + tok)
	if err != nil {
		return nil, 0, err
	}
	defer r.Body.Close()
	_, _ = io.Copy(io.Discard, r.Body)
	return r.Header, r.StatusCode, nil
}

// doRealTask records a task worth watching: Notepad, a line of text typed into
// it, and the Time/Date command from the Edit menu. Every click is a real click
// on a control that has a name, which is what the guide reads to label a step.
func doRealTask() error {
	np := exec.Command("notepad.exe")
	if err := np.Start(); err != nil {
		return fmt.Errorf("could not start Notepad: %w", err)
	}
	// Its window has to exist before anything can be clicked in it.
	var x, y, w, h int
	var hwnd uintptr
	var ok bool
	for i := 0; i < 40; i++ {
		time.Sleep(250 * time.Millisecond)
		if hwnd, x, y, w, h, ok = window.FindWindow("Notepad", "notepad"); ok {
			break
		}
	}
	if !ok {
		return errors.New("Notepad never opened a window")
	}
	// Somewhere a person would put it, and somewhere the take can be cut to: a
	// window the shell dropped wherever it liked is not a demo anyone can
	// watch, and it makes the frame the crop produces unpredictable.
	if window.MoveWindow(hwnd, 40, 40, 700, 500) {
		time.Sleep(300 * time.Millisecond)
		if r, ok := window.RectOf(hwnd); ok {
			x, y, w, h = r[0], r[1], r[2], r[3]
		}
	}
	fmt.Printf("prove: the task window is at %d,%d %dx%d\n", x, y, w, h)
	if fr, ok := window.FrameRect(hwnd); ok {
		fmt.Printf("prove: the window as drawn is at %d,%d %dx%d\n", fr[0], fr[1], fr[2], fr[3])
	}

	// A click in the text area puts Notepad in front and gives it the keyboard.
	events.ClickScreen(x+w/2, y+h/2)
	time.Sleep(400 * time.Millisecond)
	for _, vk := range []uint32{0x49, 0x4E, 0x56, 0x4F, 0x49, 0x43, 0x45, 0x20, 0x34, 0x38, 0x32, 0x31} {
		events.SyntheticType(vk)
		time.Sleep(60 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
	events.SyntheticType(0x0D) // Enter
	time.Sleep(200 * time.Millisecond)

	// The Edit menu, by its place on the menu bar, and the Time/Date command
	// from the menu it opens. Both are controls with names the guide can read.
	events.ClickScreen(x+60, y+42)
	time.Sleep(500 * time.Millisecond)
	events.ClickScreen(x+95, y+196)
	time.Sleep(600 * time.Millisecond)
	events.SyntheticType(0x1B) // Escape, in case the menu is still open
	time.Sleep(300 * time.Millisecond)
	return nil
}
