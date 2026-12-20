package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Bilalmesk/onceover/internal/guide"
	"github.com/Bilalmesk/onceover/internal/session"
)

// engine is the state behind the window: what is recording, what is building,
// and what went wrong. The window asks it questions; it never touches a take
// directory itself.
type engine struct {
	root  string
	token string

	mu       sync.Mutex
	sess     *session.Session
	recName  string
	recStart time.Time
	building bool
	stage    string
	done     int
	total    int
	lastErr  string
	uipos    [4]float64
	haveUI   bool
	pageErr  []string
}

func newEngine(root, token string) *engine {
	return &engine{root: root, token: token, stage: "idle"}
}

func (e *engine) routes(mux *http.ServeMux) {
	// What the window shows about itself. A person checking whether they have
	// the new build should not have to read a filename.
	mux.HandleFunc("/api/about", func(w http.ResponseWriter, r *http.Request) {
		if !e.authed(w, r) {
			return
		}
		writeJSON(w, map[string]any{"name": "Onceover", "version": version})
	})

	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		if !e.authed(w, r) {
			return
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		out := map[string]any{
			"recording": e.sess != nil,
			"building":  e.building,
			"stage":     e.stage,
		}
		if e.sess != nil {
			out["frames"] = e.sess.Frames()
			out["seconds"] = time.Since(e.recStart).Seconds()
		}
		if e.recName != "" {
			out["take"] = e.recName
		}
		if e.total > 0 {
			out["done"] = e.done
			out["total"] = e.total
		}
		if e.lastErr != "" {
			out["error"] = e.lastErr
		}
		writeJSON(w, out)
	})

	// The page reports its own errors here. A script that fails to parse, or a
	// handler that throws, leaves the window looking healthy and doing nothing.
	mux.HandleFunc("/api/uierr", func(w http.ResponseWriter, r *http.Request) {
		if !e.authed(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		b, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
		line := strings.TrimSpace(string(b))
		e.mu.Lock()
		e.pageErr = append(e.pageErr, line)
		if len(e.pageErr) > 12 {
			e.pageErr = e.pageErr[len(e.pageErr)-12:]
		}
		e.mu.Unlock()
		writeJSON(w, map[string]any{"ok": true})
	})

	// The page says where its Record button is, in its own pixels. A person's
	// click lands on the glass at a screen coordinate, so something has to
	// translate one into the other, and the page is the only thing that knows
	// where its own controls ended up.
	mux.HandleFunc("/api/uipos", func(w http.ResponseWriter, r *http.Request) {
		if !e.authed(w, r) {
			return
		}
		if r.Method == http.MethodPost {
			var p struct{ X, Y, W, H float64 }
			if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
				http.Error(w, "bad position", http.StatusBadRequest)
				return
			}
			e.mu.Lock()
			e.uipos, e.haveUI = [4]float64{p.X, p.Y, p.W, p.H}, true
			e.mu.Unlock()
			writeJSON(w, map[string]any{"ok": true})
			return
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		if !e.haveUI {
			http.Error(w, "the page has not said where its button is", http.StatusNotFound)
			return
		}
		writeJSON(w, map[string]any{"x": e.uipos[0], "y": e.uipos[1], "w": e.uipos[2], "h": e.uipos[3]})
	})

	mux.HandleFunc("/api/session/start", func(w http.ResponseWriter, r *http.Request) {
		if !e.authed(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		e.mu.Lock()
		if e.sess != nil {
			e.mu.Unlock()
			http.Error(w, "already recording", http.StatusConflict)
			return
		}
		name := "take-" + time.Now().UTC().Format("20060102-150405")
		e.mu.Unlock()

		// Out of the way before the first frame is taken. While a task is being
		// recorded this window is not part of the task: sitting on top of it
		// makes the clip look like a recording of two programs fighting, and it
		// hides the thing the guide is meant to teach.
		appGetOutOfTheWay()
		time.Sleep(250 * time.Millisecond)

		s, err := session.Start(filepath.Join(e.root, name), name, 24, e.stopFromKey)
		if err != nil {
			appComeBack()
			e.fail(w, err)
			return
		}
		e.mu.Lock()
		e.sess, e.recName, e.recStart, e.stage, e.lastErr = s, name, time.Now(), "recording", ""
		e.mu.Unlock()
		// Something on screen says how to stop, for as long as the take lasts:
		// the window is minimised, so the notification area is all there is.
		appShowRecordingNotice(e.stopFromKey)
		writeJSON(w, map[string]any{"recording": true, "take": name})
	})

	mux.HandleFunc("/api/session/stop", func(w http.ResponseWriter, r *http.Request) {
		if !e.authed(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		name, err := e.stopRecording()
		if errors.Is(err, errNotRecording) {
			http.Error(w, "not recording", http.StatusConflict)
			return
		}
		if err != nil {
			e.fail(w, err)
			return
		}
		// The build is already running by the time this answers, so the window
		// has one thing to wait for whether the recording was stopped by this
		// click or by the stop key.
		writeJSON(w, map[string]any{"take": name, "building": true})
	})

	mux.HandleFunc("/api/build", func(w http.ResponseWriter, r *http.Request) {
		if !e.authed(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		name := filepath.Base(r.URL.Query().Get("take"))
		if name == "" || name == "." {
			http.Error(w, "take is required", http.StatusBadRequest)
			return
		}
		if !e.startBuild(name) {
			http.Error(w, "already building", http.StatusConflict)
			return
		}
		writeJSON(w, map[string]any{"building": true, "take": name})
	})

	// The person's own list of steps, saved and rebuilt. This is the one route
	// the review step needs: the take derives what happened, and this is where
	// a person can say it differently. Reading needs no route of its own -
	// /api/take/<name> already returns the list the build wrote.
	mux.HandleFunc("/api/steps", func(w http.ResponseWriter, r *http.Request) {
		if !e.authed(w, r) {
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		name := filepath.Base(r.URL.Query().Get("take"))
		if name == "" || name == "." {
			http.Error(w, "take is required", http.StatusBadRequest)
			return
		}
		var body struct {
			Steps []guide.Row `json:"steps"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
			http.Error(w, "bad step list: "+err.Error(), http.StatusBadRequest)
			return
		}
		if err := guide.ValidEdits(body.Steps); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		dir := filepath.Join(e.root, name, "out")
		if !fileExists(filepath.Join(dir, "steps.json")) {
			http.Error(w, "no such take", http.StatusNotFound)
			return
		}
		b, err := json.MarshalIndent(body.Steps, "", "  ")
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if err := os.WriteFile(filepath.Join(dir, "steps.json"), append(b, '\n'), 0o644); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if !e.startBuild(name) {
			http.Error(w, "already building", http.StatusConflict)
			return
		}
		writeJSON(w, map[string]any{"saved": len(body.Steps), "building": true, "take": name})
	})

	mux.HandleFunc("/api/open", func(w http.ResponseWriter, r *http.Request) {
		if !e.authed(w, r) {
			return
		}
		// Which outputs exist for a take, so the window can offer them.
		name := filepath.Base(r.URL.Query().Get("take"))
		dir := filepath.Join(e.root, name, "out")
		writeJSON(w, map[string]any{
			"clip":  fileExists(filepath.Join(dir, "clip.mp4")),
			"guide": fileExists(filepath.Join(dir, "guide.html")),
			"demo":  fileExists(filepath.Join(dir, "demo.html")),
			"md":    fileExists(filepath.Join(dir, "guide.md")),
			"gif":   fileExists(filepath.Join(dir, "preview.gif")),
		})
	})
}

var errNotRecording = errors.New("not recording")

// stopRecording ends the take in progress and starts its build. It is the one
// path a recording ends by, whether the person clicked Stop in the window or
// pressed the stop key with the window out of the way.
func (e *engine) stopRecording() (string, error) {
	e.mu.Lock()
	s := e.sess
	name := e.recName
	if s == nil {
		e.mu.Unlock()
		return "", errNotRecording
	}
	e.sess = nil
	e.stage = "finishing the recording"
	e.mu.Unlock()
	appHideRecordingNotice()

	// The capture ends inside Stop, and the window comes back after it: the
	// restore must not be in the last frames of the take, and the cut to the
	// window the task happened in needs that window still on screen.
	_, err := s.Stop()
	appComeBack()
	if err != nil {
		e.mu.Lock()
		e.lastErr, e.stage = err.Error(), "idle"
		e.mu.Unlock()
		return name, err
	}
	e.startBuild(name)
	return name, nil
}

// stopFromKey is what the stop key runs. It is called from the recorder's own
// goroutine, so it must not wait for the hook thread.
func (e *engine) stopFromKey() {
	fmt.Println("stop key: pressed, ending the recording")
	if _, err := e.stopRecording(); err != nil {
		fmt.Printf("stop key: %v\n", err)
	}
}

// startBuild runs the pipeline for one take in the background and reports the
// stage it is in. It returns false when a build is already running, so a caller
// cannot start two over the same take.
func (e *engine) startBuild(name string) bool {
	e.mu.Lock()
	if e.building {
		e.mu.Unlock()
		return false
	}
	e.building, e.stage, e.lastErr, e.done, e.total = true, "starting", "", 0, 0
	e.mu.Unlock()

	go func() {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		finished := make(chan error, 1)
		go func() {
			// No title is passed: the build names the guide after the window
			// the task was recorded in, which is what a person would call it.
			_, err := buildTake(filepath.Join(e.root, name), buildOptions{
				Quiet: true, Ctx: ctx,
				Progress: func(stage string, done, total int) {
					e.mu.Lock()
					e.stage, e.done, e.total = stage, done, total
					e.mu.Unlock()
					if total > 0 {
						fmt.Printf("build %s: %d of %d\n", stage, done, total)
					} else {
						fmt.Println("build " + stage)
					}
				},
			})
			finished <- err
		}()

		select {
		case err := <-finished:
			e.mu.Lock()
			e.building = false
			if err != nil {
				e.lastErr = err.Error()
				e.stage = "failed"
			} else {
				e.stage = "done"
			}
			e.mu.Unlock()
		case <-time.After(10 * time.Minute):
			cancel()
			// A build that never finishes is worse than one that fails: the
			// person watching cannot tell whether to wait.
			e.mu.Lock()
			e.building = false
			e.lastErr = fmt.Sprintf("build did not finish within 10 minutes, last stage: %s", e.stage)
			e.stage = "timed out"
			e.mu.Unlock()
			fmt.Println("build timed out at stage: " + e.stage)
		}
	}()
	return true
}

// authed is the one gate every engine route goes through.
func (e *engine) authed(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Query().Get("token") == e.token {
		return true
	}
	http.Error(w, "forbidden", http.StatusForbidden)
	return false
}

func (e *engine) fail(w http.ResponseWriter, err error) {
	e.mu.Lock()
	e.lastErr = err.Error()
	e.stage = "idle"
	e.mu.Unlock()
	http.Error(w, err.Error(), 500)
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

var _ = json.Marshal

// pageError is what the page said about itself, newest last.
func (e *engine) pageError() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]string, len(e.pageErr))
	copy(out, e.pageErr)
	return out
}
