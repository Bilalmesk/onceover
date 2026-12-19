//go:build windows

package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Bilalmesk/onceover/internal/window"
)

// cmdUI is the app: the engine on loopback, and a real window hosting it.
//
// --smoke is for CI: it opens the window, waits for WebView2 to report that it
// navigated, prints what happened and exits. A hosted runner has no one to look
// at the window, so the exit code is the evidence: zero only when the window
// was created, WebView2 initialised and the page was navigated to.
func cmdUI(args []string) {
	fs := flag.NewFlagSet("ui", flag.ExitOnError)
	dir := fs.String("dir", "takes", "directory holding takes")
	ui := fs.String("ui", "ui", "directory holding the window's page")
	smoke := fs.Int("smoke", 0, "close after N seconds and report what happened")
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

	if *smoke > 0 {
		go func() {
			select {
			case err := <-ready:
				if err != nil {
					fmt.Printf("FAIL: window: %v\n", err)
					os.Exit(1)
				}
				fmt.Println("window: created, WebView2 initialised, page navigated")
				time.Sleep(time.Duration(*smoke) * time.Second)
				fmt.Println("PASS: window opened and stayed open")
				// Close the way a person would, and let the message loop
				// finish: exiting from here would leave WebView2 to tear
				// itself down during process exit.
				window.Close()
			case <-time.After(45 * time.Second):
				fmt.Println("FAIL: window: WebView2 did not initialise within 45s")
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
	if *smoke > 0 {
		fmt.Println("PASS: window closed cleanly")
	}
}
