package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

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
	lastErr  string
}

func newEngine(root, token string) *engine {
	return &engine{root: root, token: token, stage: "idle"}
}

func (e *engine) routes(mux *http.ServeMux) {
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
			out["take"] = e.recName
		}
		if e.lastErr != "" {
			out["error"] = e.lastErr
		}
		writeJSON(w, out)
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

		s, err := session.Start(filepath.Join(e.root, name), name, 24)
		if err != nil {
			e.fail(w, err)
			return
		}
		e.mu.Lock()
		e.sess, e.recName, e.recStart, e.stage, e.lastErr = s, name, time.Now(), "recording", ""
		e.mu.Unlock()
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
		e.mu.Lock()
		s := e.sess
		name := e.recName
		e.stage = "finishing the recording"
		e.mu.Unlock()
		if s == nil {
			http.Error(w, "not recording", http.StatusConflict)
			return
		}
		take, err := s.Stop()
		e.mu.Lock()
		e.sess = nil
		e.stage = "idle"
		e.mu.Unlock()
		if err != nil {
			e.fail(w, err)
			return
		}
		writeJSON(w, map[string]any{"take": name, "seconds": float64(take.DurationM) / 1000})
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
		e.mu.Lock()
		if e.building {
			e.mu.Unlock()
			http.Error(w, "already building", http.StatusConflict)
			return
		}
		e.building, e.stage, e.lastErr = true, "building", ""
		e.mu.Unlock()

		go func() {
			n, err := buildTake(filepath.Join(e.root, name), buildOptions{
				Title: "How to " + name, Quiet: true,
			})
			e.mu.Lock()
			e.building = false
			e.stage = "idle"
			if err != nil {
				e.lastErr = err.Error()
			} else {
				e.stage = fmt.Sprintf("%d steps", n)
			}
			e.mu.Unlock()
		}()
		writeJSON(w, map[string]any{"building": true, "take": name})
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
		})
	})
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
