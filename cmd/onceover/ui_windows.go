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
// --smoke is for CI: it opens the window, waits for WebView2 to report that it
// navigated, prints what happened and exits. A hosted runner has no one to look
// at the window, so the exit code is the evidence: zero only when the window
// was created, WebView2 initialised and the page was navigated to.
//
// --prove goes further, and it is the thing that matters: it clicks the
// window's own Record button with a real mouse click on the glass, does a short
// task, clicks Stop, waits for the window's own build, and checks that a clip,
// a guide and a walkthrough came out. No command line is involved in any of it,
// because that is how the app will be used.
func cmdUI(args []string) {
	fs := flag.NewFlagSet("ui", flag.ExitOnError)
	dir := fs.String("dir", "takes", "directory holding takes")
	ui := fs.String("ui", "ui", "directory holding the window's page")
	smoke := fs.Int("smoke", 0, "close after N seconds and report what happened")
	prove := fs.Bool("prove", false, "record a task with a real click on Record, build, and check the outputs")
	width := fs.Int("width", 1280, "window width")
	height := fs.Int("height", 860, "window height")
	_ = fs.Parse(args)

	url, srv, err := startEngine(*dir, *ui, "127.0.0.1:0")
	if err != nil {
		fatal("engine: " + err.Error())
	}
	defer srv.Close()

	ready := make(chan error, 1)
	profile := filepath.Join(os.TempDir(), "onceover-webview")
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

	err = window.Run(window.Options{
		Title: "Onceover", URL: url,
		Width: *width, Height: *height, UserData: profile, Ready: ready,
	})
	if err != nil {
		fatal("window: " + err.Error())
	}
	if *smoke > 0 || *prove {
		fmt.Println("PASS: window closed cleanly")
	}
}

// proveFlow drives the app the way a person would: one real mouse click on the
// Record button the page has said where it is, a short task, one more click to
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

	// First, what the engine actually serves. If the page or its script is not
	// there, that is the failure, and saying it now beats waiting forty seconds
	// for a rectangle that cannot come.
	for _, path := range []string{"/", "/ui/live.js"} {
		_, code, err := apiGet(base, tok, path)
		if err != nil {
			fmt.Printf("prove: GET %s failed: %v\n", path, err)
			continue
		}
		fmt.Printf("prove: GET %s -> %d\n", path, code)
		if code != 200 {
			dumpEngineLog(base, tok)
			return fmt.Errorf("the window's engine does not serve %s (status %d)", path, code)
		}
	}

	// The page reports where its button is as soon as it can; give it a moment
	// and say so plainly if it never does.
	var pos uiPos
	found := false
	deadline := time.Now().Add(40 * time.Second)
	for time.Now().Before(deadline) {
		p, code, err := apiGet(base, tok, "/api/uipos")
		if err == nil && code == 200 {
			var raw struct{ X, Y, W, H float64 }
			if json.Unmarshal(p, &raw) == nil && raw.W > 0 && raw.H > 0 {
				pos = uiPos{raw.X, raw.Y, raw.W, raw.H}
				found = true
				break
			}
		}
		time.Sleep(500 * time.Millisecond)
	}
	if !found {
		dumpEngineLog(base, tok)
		return errors.New("the page never said where its Record button is, so nothing was clicked")
	}
	fmt.Printf("prove: the page puts Record at %.0f,%.0f (%.0fx%.0f)\n", pos.X, pos.Y, pos.W, pos.H)
	if b, code, err := apiGet(base, tok, "/api/log"); err == nil && code == 200 {
		var l struct {
			Requests []string `json:"requests"`
		}
		if json.Unmarshal(b, &l) == nil {
			fmt.Printf("prove: the page asked for %d things: %v\n", len(l.Requests), l.Requests)
		}
	}

	clickRecord := func() error {
		// Ask again each time: the button widens when it says Stop 12s, and a
		// click placed from the old rectangle would land beside it.
		p, code, err := apiGet(base, tok, "/api/uipos")
		if err == nil && code == 200 {
			var raw struct{ X, Y, W, H float64 }
			if json.Unmarshal(p, &raw) == nil && raw.W > 0 {
				pos = uiPos{raw.X, raw.Y, raw.W, raw.H}
			}
		}
		ox, oy, scale, ok := window.ClientOrigin()
		if !ok {
			return errors.New("the window cannot say where it is on screen")
		}
		x := ox + int((pos.X+pos.W/2)*scale)
		y := oy + int((pos.Y+pos.H/2)*scale)
		fmt.Printf("prove: clicking the window's Record button at %d,%d\n", x, y)
		events.SyntheticClick(x, y)
		return nil
	}

	if err := clickRecord(); err != nil {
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
	events.SyntheticClick(ox+180, oy+220)
	time.Sleep(350 * time.Millisecond)
	events.SyntheticClick(ox+320, oy+260)
	time.Sleep(350 * time.Millisecond)
	for _, vk := range []uint32{0x49, 0x4E, 0x56, 0x20, 0x34, 0x38, 0x32, 0x31} {
		events.SyntheticType(vk)
		time.Sleep(70 * time.Millisecond)
	}
	time.Sleep(900 * time.Millisecond)

	if err := clickRecord(); err != nil {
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
