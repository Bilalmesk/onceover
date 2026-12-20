package main

import (
	"fmt"
	"strings"

	"github.com/Bilalmesk/onceover/internal/model"
)

// windowFront answers when the take's own window came to the front, from the
// take's own focus events. Everything before that moment is another window, and
// a clip that opens on it is the one defect in this product that re-recording
// cannot fix: the runner's console is the harmless version, somebody's inbox is
// one recording away.
//
// It returns the millisecond the window came to the front and the window's own
// name. No titled events at all means the take has no evidence either way - a
// take from a platform that does not report focus - and the clip is left to
// start where it always did. Titled events that never name the window the first
// action landed in is a refusal: a take that cannot produce a clean clip should
// fail loudly rather than ship a plausible one.
func windowFront(events []model.Event) (int64, string, error) {
	firstAction := int64(-1)
	for _, e := range events {
		if e.Type == "click" || e.Type == "type" || e.Type == "key" {
			if firstAction < 0 || e.T < firstAction {
				firstAction = e.T
			}
		}
	}
	if firstAction < 0 {
		return 0, "", nil
	}
	titled := 0
	for _, e := range events {
		if e.Type == "focus" && strings.TrimSpace(e.Title) != "" {
			titled++
		}
	}
	if titled == 0 {
		return 0, "", nil
	}
	// The window the take is about is the one in front when the first thing
	// happened: the last focus change before it.
	name, from := "", int64(-1)
	for _, e := range events {
		if e.Type != "focus" || strings.TrimSpace(e.Title) == "" || e.T > firstAction {
			continue
		}
		name, from = strings.TrimSpace(e.Title), e.T
	}
	if from < 0 {
		return 0, "", fmt.Errorf("the take has focus events but none before the first action, so the clip cannot be told which window it is about")
	}
	// The moment that window came to the front is the last focus change to it
	// at or before the action, not the first: a window that was in front, then
	// was not, then was again is only the take's from the last time.
	for _, e := range events {
		if e.Type == "focus" && strings.TrimSpace(e.Title) == name && e.T <= firstAction && e.T > 0 {
			from = e.T
		}
	}
	return from, name, nil
}
