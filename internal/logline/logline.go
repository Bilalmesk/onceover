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

// Edge is the take's own left edge, checked against the pixels beside it.
//
// A window's border does not continue the desktop behind it, so a region whose
// edge matches the column outside it on most rows is carrying a strip of the
// desktop into the take. The line says which of the three happened - the edge
// was the window's, it was the desktop and was moved in, or it is still the
// desktop - and it carries both rectangles, because "moved in 4 px" without the
// window's own rectangle is a number nobody can check.
func Edge(asked, used [4]int, moved, percent, distinct, away int) string {
	switch {
	case moved == 0:
		return fmt.Sprintf("crop: the take's left edge is the window's own at x=%d (the column outside it differs on %d%% of rows, the edge has %d colours, and it matches the desktop elsewhere on %d%% of rows; the window is at %d,%d %dx%d)",
			used[0], 100-percent, distinct, away, asked[0], asked[1], asked[2], asked[3])
	case percent < 90:
		return fmt.Sprintf("crop: the take's left edge was the desktop, so it moved in %d px: the window is at %d,%d %dx%d and the take is %d,%d %dx%d (the column outside it now differs on %d%% of rows, the edge has %d colours, and it matches the desktop elsewhere on %d%% of rows)",
			moved, asked[0], asked[1], asked[2], asked[3], used[0], used[1], used[2], used[3], 100-percent, distinct, away)
	default:
		return fmt.Sprintf("crop: the take's left edge is still the desktop after %d px: the window is at %d,%d %dx%d and the take is %d,%d %dx%d (the column outside it matches on %d%% of rows, the edge has %d colours, and it matches the desktop elsewhere on %d%% of rows)",
			moved, asked[0], asked[1], asked[2], asked[3], used[0], used[1], used[2], used[3], percent, distinct, away)
	}
}

// EdgeNoOutside is the case a maximised window produces: its left edge is the
// screen's left edge, so there is no column outside it to compare with. It says
// so instead of passing, because a maximised window is the commonest state
// there is and a silent pass there would make the check worthless exactly where
// it is used most.
func EdgeNoOutside(region [4]int) string {
	return fmt.Sprintf("crop: the take starts at the screen's left edge (x=%d), so its left edge was not checked against a column outside it", region[0])
}

// EdgeUnknown is the same check when it could not be made at all. It says so
// rather than printing nothing: a check that silently does not run is how a
// strip of wallpaper survives a release.
func EdgeUnknown(err error) string {
	return fmt.Sprintf("crop: the take's left edge was not checked: %v", err)
}
