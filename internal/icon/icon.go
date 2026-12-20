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

//go:embed icon.ico
var ico []byte

// PNG is the icon as it is drawn: 256x256, transparent outside the rounded
// square. Everything that needs a size scales it from here.
func PNG() []byte { return png }

// ICO is the same drawing as a Windows icon file, in the sizes the shell asks
// for. The installer writes it beside the app so the shortcuts it creates carry
// the mark, which is what a person double-clicks.
func ICO() []byte { return ico }
