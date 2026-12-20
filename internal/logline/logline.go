// Package logline owns the lines the app prints that the build script greps.
//
// A shell script and a Go program cannot share a string, so they share this:
// the format lives here, the script's own patterns are read back in the test,
// and a change to either that breaks the other fails `go test` instead of
// failing a run a day later. The line that made this package necessary was a
// card geometry nobody printed: the script asked for it, found nothing, and
// threw "the build did not say where the card is" on a build that was fine.
package logline

import "fmt"

// Card is where the capture sits in the finished clip: the source size, the
// card's size and place, and the frame around it.
func Card(vw, vh, cw, ch, cx, cy, ow, oh int) string {
	return fmt.Sprintf("clip: source %dx%d -> card %dx%d at %d,%d in %dx%d",
		vw, vh, cw, ch, cx, cy, ow, oh)
}

// Drawn is the window as Windows draws it, beside the rectangle it reserves for
// it: the difference is the invisible border.
func Drawn(drawn, plain [4]int) string {
	return fmt.Sprintf("crop: the window is at %d,%d %dx%d as drawn (GetWindowRect says %d,%d %dx%d)",
		drawn[0], drawn[1], drawn[2], drawn[3], plain[0], plain[1], plain[2], plain[3])
}

// Cut is the take's rectangle beside the drawn one. The cut is the drawn rect
// with each coordinate rounded down to an even pixel, because the 4:2:0 encoder
// cannot take an odd one, and both numbers are here so the one-pixel difference
// is explained by the line rather than wondered about.
func Cut(title string, cut, drawn [4]int) string {
	return fmt.Sprintf("crop: the task happened in %q; the take is %d,%d %dx%d (the window as drawn is %d,%d %dx%d)",
		title, cut[0], cut[1], cut[2], cut[3], drawn[0], drawn[1], drawn[2], drawn[3])
}
