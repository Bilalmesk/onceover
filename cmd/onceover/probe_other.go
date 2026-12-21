//go:build !windows

package main

import (
	"fmt"
	"os"
)

// cmdProbe exists only on Windows: it is how a run shows what the accessibility
// tree said about a real control, and there is no accessibility tree here.
func cmdProbe(args []string) {
	fmt.Println("probe is Windows-only: it asks the accessibility tree about a real control")
	os.Exit(2)
}
