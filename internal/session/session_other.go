//go:build !windows

package session

import (
	"errors"

	"github.com/Bilalmesk/onceover/internal/model"
)

// Session is a recording in progress. On this platform there is no window to
// record from, so the app says so instead of pretending.
type Session struct{}

// Start reports that recording from the app is Windows-only.
func Start(dir, name string, fps int, onStop func()) (*Session, error) {
	return nil, errors.New("recording from the app is Windows-only; use `onceover record` on this platform")
}

// Frames reports nothing, because nothing is being captured.
func (s *Session) Frames() int { return 0 }

// Stop does nothing.
func (s *Session) Stop() (*model.Take, error) {
	return nil, errors.New("nothing is recording")
}
