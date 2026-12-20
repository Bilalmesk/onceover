package main

import (
	"bytes"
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
	"sync"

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

func engineMux(root, uiDir, tok string) http.Handler {
	authed := func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Query().Get("token") == tok {
			return true
		}
		// The window shows the guide and the walkthrough inside itself, as
		// pages of the app. A page inside a frame asks for its own pictures and
		// its own links with no query string on them, so the token the page was
		// opened with is kept in a cookie for exactly those requests: same
		// origin, same run, and it dies with the process.
		if c, err := r.Cookie("oc"); err == nil && c.Value == tok {
			return true
		}
		http.Error(w, "forbidden", http.StatusForbidden)
		return false
	}

	mux := http.NewServeMux()
	eng := newEngine(root, tok)
	eng.routes(mux)

	// What the window's page asked for, in order. A page that fails to load a
	// script, or a request that comes back 404, is invisible from the outside:
	// the window opens, the page looks fine, and nothing happens. This is the
	// record that turns that into a name.
	rec := &reqLog{}
	mux.HandleFunc("/api/log", func(w http.ResponseWriter, r *http.Request) {
		if !authed(w, r) {
			return
		}
		writeJSON(w, map[string]any{"requests": rec.list(), "pageReports": eng.pageError()})
	})
	// The window opens at "/", and the page asks for its own images relative to
	// that, so "/" has to serve the page and everything else beside it. A 404
	// here is not harmless: it is a broken picture in the app he opens.
	// Types are set here rather than sniffed. A script served with a type the
	// renderer will not execute is refused silently: the request succeeds, the
	// script never runs, and nothing anywhere says why.
	typed := func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch strings.ToLower(filepath.Ext(r.URL.Path)) {
			case ".js", ".mjs":
				w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			case ".css":
				w.Header().Set("Content-Type", "text/css; charset=utf-8")
			case ".html", ".htm", "":
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
			case ".png":
				w.Header().Set("Content-Type", "image/png")
			case ".svg":
				w.Header().Set("Content-Type", "image/svg+xml")
			case ".json":
				w.Header().Set("Content-Type", "application/json")
			}
			h.ServeHTTP(w, r)
		})
	}
	uiFiles := http.FileServer(http.Dir(uiDir))
	noStore := func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// The app and its scripts change when the app does. A cached copy of
			// either is a window running yesterday's code while the binary is
			// today's, which looks exactly like a broken page.
			w.Header().Set("Cache-Control", "no-store, must-revalidate")
			w.Header().Set("Pragma", "no-cache")
			w.Header().Set("Expires", "0")
			h.ServeHTTP(w, r)
		})
	}
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			noStore(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				// The page is served with its script already inside it. The app
				// ships its own UI, so a second request over loopback has no
				// reason to exist - and in WebView2 that request is answered
				// 200 and then declined by the renderer, which leaves a page
				// that renders and does nothing.
				body, err := inlinePage(filepath.Join(uiDir, "app.html"), filepath.Join(uiDir, "live.js"))
				if err != nil {
					http.Error(w, err.Error(), 500)
					return
				}
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Header().Set("Content-Length", fmt.Sprint(len(body)))
				http.SetCookie(w, &http.Cookie{
					Name: "oc", Value: tok, Path: "/",
					HttpOnly: true, SameSite: http.SameSiteStrictMode,
				})
				_, _ = w.Write(body)
			})).ServeHTTP(w, r)
			return
		}
		typed(noStore(uiFiles)).ServeHTTP(w, r)
	})
	mux.Handle("/ui/", http.StripPrefix("/ui/", typed(noStore(uiFiles))))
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
	return rec.wrap(mux)
}

// reqLog keeps the last requests the engine answered, so a failure can say what
// the page asked for and what it got instead of only that nothing arrived.
type reqLog struct {
	mu  sync.Mutex
	all []string
}

func (l *reqLog) add(line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.all = append(l.all, line)
	// A check that polls the engine while it waits for the page would otherwise
	// push the page's own requests out of this list and make an empty list look
	// like a page that was never fetched.
	if len(l.all) > 240 {
		l.all = l.all[len(l.all)-240:]
	}
}

func (l *reqLog) list() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]string, len(l.all))
	copy(out, l.all)
	return out
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (s *statusWriter) WriteHeader(code int) {
	s.code = code
	s.ResponseWriter.WriteHeader(code)
}

func (l *reqLog) wrap(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sw := &statusWriter{ResponseWriter: w, code: 200}
		h.ServeHTTP(sw, r)
		line := fmt.Sprintf("%s %s %d", r.Method, r.URL.Path, sw.code)
		l.add(line)
		// Also to the log the harness keeps, so the order of what the page asked
		// for is visible even after the ring buffer has moved on.
		fmt.Println("http: " + line)
	})
}

type takeRow struct {
	Name     string  `json:"name"`
	Width    int     `json:"width"`
	Height   int     `json:"height"`
	Seconds  float64 `json:"seconds"`
	Clip     bool    `json:"clip"`
	Guide    bool    `json:"guide"`
	Demo     bool    `json:"demo"`
	Md       bool    `json:"md"`
	Gif      bool    `json:"gif"`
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
			Md:      exists(p.Out("guide.md")),
			Gif:     exists(p.Out("preview.gif")),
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
		// The two exports a person shares rather than opens in the app: the
		// Markdown they paste, and the short loop they put at the top of it.
		"md":  exists(p.Out("guide.md")),
		"gif": exists(p.Out("preview.gif")),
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

// inlinePage puts the page's script inside the page. The script stays a file of
// its own in the repository, so it is reviewable and diffable; it is the served
// document that carries it inline.
func inlinePage(pagePath, jsPath string) ([]byte, error) {
	page, err := os.ReadFile(pagePath)
	if err != nil {
		return nil, err
	}
	js, err := os.ReadFile(jsPath)
	if err != nil {
		// No script to inline is not a failure of the page: it still renders.
		return page, nil
	}
	const tag = `<script src="/ui/live.js"`
	i := bytes.Index(page, []byte(tag))
	if i < 0 {
		return page, nil
	}
	end := bytes.Index(page[i:], []byte("</script>"))
	if end < 0 {
		return page, nil
	}
	end += i + len("</script>")
	// A literal closing tag inside the script would end it early and truncate
	// it, which is a page that renders and does nothing. It is escaped rather
	// than trusted not to appear.
	js = bytes.ReplaceAll(js, []byte("</script"), []byte("<\\/script"))
	out := make([]byte, 0, len(page)+len(js)+32)
	out = append(out, page[:i]...)
	out = append(out, []byte("<script>\n")...)
	out = append(out, js...)
	out = append(out, []byte("\n</script>")...)
	out = append(out, page[end:]...)
	return out, nil
}
