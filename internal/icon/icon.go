// Package icon holds the app's own icon.
//
// It is one drawing, embedded in the binary so the window and the notification
// area show the app rather than the generic Windows mark, and served beside the
// page so the window has a favicon instead of a 404. ui/icon.png and
// internal/icon/icon.png are the same bytes; CI compares them.
package icon

import _ "embed"

//go:embed icon.png
var png []byte

// PNG is the icon as it is drawn: 256x256, transparent outside the rounded
// square. Everything that needs a size scales it from here.
func PNG() []byte { return png }
