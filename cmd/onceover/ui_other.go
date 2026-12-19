//go:build !windows

package main

import (
	"flag"
	"fmt"
)

// cmdUI on a box that is not Windows starts the engine and prints where to
// look. The window itself is a Win32 frame hosting WebView2, so it only exists
// there; on Linux this is the development path.
func cmdUI(args []string) {
	fs := flag.NewFlagSet("ui", flag.ExitOnError)
	dir := fs.String("dir", "takes", "directory holding takes")
	ui := fs.String("ui", "ui", "directory holding the window's page")
	_ = fs.Parse(args)
	url, srv, err := startEngine(*dir, *ui, "127.0.0.1:0")
	if err != nil {
		fatal("engine: " + err.Error())
	}
	defer srv.Close()
	fmt.Println("the window is Windows-only; the engine is up at:")
	fmt.Println(url)
	select {}
}
