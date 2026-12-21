package main

import (
	"strings"

	"github.com/Bilalmesk/onceover/internal/model"
)

// sameWindow compares two window titles for the same window.
//
// The title changes when the document does: Notepad's "Untitled - Notepad"
// becomes "*Untitled - Notepad" on the first keystroke. Comparing titles
// exactly makes that look like a different window, which would mask the whole
// rest of a clip as "somebody else's screen".
func sameWindow(a, b string) bool {
	norm := func(s string) string {
		s = strings.TrimSpace(s)
		s = strings.TrimPrefix(s, "*")
		return strings.TrimSpace(s)
	}
	a, b = norm(a), norm(b)
	return a != "" && b != "" && strings.EqualFold(a, b)
}

// awaySpans is every stretch, in event milliseconds, where the take's own
// window was not the one in front.
//
// A clip may only contain the take's window. The opening has been enforced for
// a while; the middle was not, and a person who alt-tabs to their inbox and
// back got their inbox in the video. These are the stretches to cover.
func awaySpans(events []model.Event, name string, end int64) [][2]int64 {
	var spans [][2]int64
	var start int64 = -1
	for _, e := range events {
		if e.Type != "focus" || strings.TrimSpace(e.Title) == "" {
			continue
		}
		if sameWindow(e.Title, name) {
			if start >= 0 && e.T > start {
				spans = append(spans, [2]int64{start, e.T})
			}
			start = -1
			continue
		}
		if start < 0 {
			start = e.T
		}
	}
	if start >= 0 && end > start {
		spans = append(spans, [2]int64{start, end})
	}
	return spans
}
