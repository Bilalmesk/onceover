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

// cmdServe is how the window talks to the engine. It listens on the loopback
// interface only, on a random port, and every request has to carry a token
// generated for this run, so nothing else on the machine can read the takes
// through it.
func cmdServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	dir := fs.String("dir", "takes", "directory holding takes")
	ui := fs.String("ui", "ui", "directory holding the window's page")
	addr := fs.String("addr", "127.0.0.1:0", "listen address")
	_ = fs.Parse(args)

	root, err := filepath.Abs(*dir)
	if err != nil {
		fatal(err.Error())
	}
	uiDir, err := filepath.Abs(*ui)
	if err != nil {
		fatal(err.Error())
	}

	token := make([]byte, 16)
	if _, err := rand.Read(token); err != nil {
		fatal(err.Error())
	}
	tok := hex.EncodeToString(token)

	authed := func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Query().Get("token") == tok {
			return true
		}
		http.Error(w, "forbidden", http.StatusForbidden)
		return false
	}

	mux := http.NewServeMux()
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
		// /out/<take>/<rest>: the take name is a base name, so a request can
		// never climb out of the takes directory.
		rest := strings.TrimPrefix(r.URL.Path, "/out/")
		parts := strings.SplitN(rest, "/", 2)
		if len(parts) != 2 {
			http.NotFound(w, r)
			return
		}
		path := filepath.Join(root, filepath.Base(parts[0]), "out", filepath.Clean("/"+parts[1]))
		if !strings.HasPrefix(path, filepath.Join(root, filepath.Base(parts[0]), "out")) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		http.ServeFile(w, r, path)
	})

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		fatal(err.Error())
	}
	url := fmt.Sprintf("http://%s/?token=%s", ln.Addr().String(), tok)
	fmt.Printf("window: %s\n", url)
	if err := http.Serve(ln, mux); err != nil {
		fatal(err.Error())
	}
}

type takeRow struct {
	Name    string  `json:"name"`
	Title   string  `json:"title,omitempty"`
	Width   int     `json:"width"`
	Height  int     `json:"height"`
	Seconds float64 `json:"seconds"`
	Clip    bool    `json:"clip"`
	Guide   bool    `json:"guide"`
	Demo    bool    `json:"demo"`
	Steps   int     `json:"steps"`
}

func listTakes(root string) ([]takeRow, error) {
	ents, err := os.ReadDir(root)
	if err != nil {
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
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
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
