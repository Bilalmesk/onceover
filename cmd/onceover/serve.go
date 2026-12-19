package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Bilalmesk/onceover/internal/project"
)

// cmdServe is how the window talks to the engine: a loopback server on a random
// port with a token generated for this run, so nothing else on the machine can
// read the takes through it.
func cmdServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	dir := fs.String("dir", "takes", "directory holding takes")
	ui := fs.String("ui", "ui", "directory holding the window's page")
	addr := fs.String("addr", "127.0.0.1:0", "listen address")
	_ = fs.Parse(args)

	url, srv, err := startEngine(*dir, *ui, *addr)
	if err != nil {
		fatal(err.Error())
	}
	fmt.Printf("window: %s\n", url)
	// startEngine is already serving on its listener; this only waits.
	_ = srv
	select {}
}

// startEngine brings the loopback server up and returns its URL. The server is
// already serving; the caller owns it and must close it.
func startEngine(dir, uiDir, addr string) (string, *http.Server, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return "", nil, err
	}
	ui, err := filepath.Abs(uiDir)
	if err != nil {
		return "", nil, err
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, err
	}
	tok := hex.EncodeToString(raw)

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return "", nil, err
	}
	srv := &http.Server{Handler: engineMux(root, ui, tok)}
	go func() { _ = srv.Serve(ln) }()
	return fmt.Sprintf("http://%s/?token=%s", ln.Addr().String(), tok), srv, nil
}

func engineMux(root, uiDir, tok string) *http.ServeMux {
	authed := func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Query().Get("token") == tok {
			return true
		}
		http.Error(w, "forbidden", http.StatusForbidden)
		return false
	}

	mux := http.NewServeMux()
	eng := newEngine(root, tok)
	eng.routes(mux)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(uiDir, "app.html"))
	})
	mux.Handle("/ui/", http.StripPrefix("/ui/", http.FileServer(http.Dir(uiDir))))
	mux.HandleFunc("/api/takes", func(w http.ResponseWriter, r *http.Request) {
		if !authed(w, r) {
			return
		}
		takes, err := listTakes(root)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		writeJSON(w, map[string]any{"takes": takes})
	})
	mux.HandleFunc("/api/take/", func(w http.ResponseWriter, r *http.Request) {
		if !authed(w, r) {
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/api/take/")
		p, err := project.Open(filepath.Join(root, filepath.Base(name)))
		if err != nil {
			http.Error(w, err.Error(), 404)
			return
		}
		steps, _ := os.ReadFile(p.Out("steps.json"))
		writeJSON(w, map[string]any{
			"take":  p.Take,
			"steps": json.RawMessage(orEmpty(steps)),
			"out":   outputSet(p),
		})
	})
	mux.HandleFunc("/out/", func(w http.ResponseWriter, r *http.Request) {
		if !authed(w, r) {
			return
		}
		// /out/<take>/<rest>. The take name is a base name and the rest is
		// cleaned, so a request cannot climb out of the takes directory.
		rest := strings.TrimPrefix(r.URL.Path, "/out/")
		parts := strings.SplitN(rest, "/", 2)
		if len(parts) != 2 {
			http.NotFound(w, r)
			return
		}
		base := filepath.Join(root, filepath.Base(parts[0]), "out")
		path := filepath.Join(base, filepath.Clean("/"+parts[1]))
		if !strings.HasPrefix(path, base) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		http.ServeFile(w, r, path)
	})
	return mux
}

type takeRow struct {
	Name     string  `json:"name"`
	Width    int     `json:"width"`
	Height   int     `json:"height"`
	Seconds  float64 `json:"seconds"`
	Clip     bool    `json:"clip"`
	Guide    bool    `json:"guide"`
	Demo     bool    `json:"demo"`
	Steps    int     `json:"steps"`
	Modified int64   `json:"modified"` // unix ms, so the window can show the newest
}

func listTakes(root string) ([]takeRow, error) {
	ents, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil // nothing recorded yet is not a failure
		}
		return nil, err
	}
	var out []takeRow
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		p, err := project.Open(filepath.Join(root, e.Name()))
		if err != nil {
			continue // not a take
		}
		row := takeRow{
			Name: e.Name(), Width: p.Take.Width, Height: p.Take.Height,
			Seconds: float64(p.Take.DurationM) / 1000,
			Clip:    exists(p.Out("clip.mp4")),
			Guide:   exists(p.Out("guide.html")),
			Demo:    exists(p.Out("demo.html")),
		}
		if st, err := os.Stat(filepath.Join(root, e.Name(), "take.json")); err == nil {
			row.Modified = st.ModTime().UnixMilli()
		}
		if b, err := os.ReadFile(p.Out("steps.json")); err == nil {
			var steps []struct {
				Title string `json:"title"`
			}
			if json.Unmarshal(b, &steps) == nil {
				row.Steps = len(steps)
			}
		}
		out = append(out, row)
	}
	// Newest first: the window shows the take that was just made.
	sort.Slice(out, func(i, j int) bool {
		if out[i].Modified != out[j].Modified {
			return out[i].Modified > out[j].Modified
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

func outputSet(p *project.Project) map[string]bool {
	return map[string]bool{
		"clip":  exists(p.Out("clip.mp4")),
		"guide": exists(p.Out("guide.html")),
		"demo":  exists(p.Out("demo.html")),
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func orEmpty(b []byte) []byte {
	if len(b) == 0 {
		return []byte("[]")
	}
	return b
}
