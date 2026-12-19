//go:build !windows

package main

import (
	"fmt"
	"os"
)

// cmdSelftest exists only on Windows: it is the proof for the capture backend
// and the input hooks, and neither exists anywhere else.
func cmdSelftest(args []string) {
	fmt.Println("selftest is Windows-only: it exercises the GDI capture and the low-level input hooks")
	os.Exit(2)
}
