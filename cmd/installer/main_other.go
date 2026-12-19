//go:build !windows

package main

import (
	"fmt"
	"os"
)

// The installer is a Windows program: it writes into LocalAppData, registers an
// uninstall entry and creates shortcuts. This stub exists so the Linux job can
// type-check the rest of the module without pretending the installer runs here.
func main() {
	fmt.Println("the installer is Windows-only")
	os.Exit(2)
}
