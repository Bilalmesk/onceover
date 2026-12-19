//go:build windows

// Package session ties the two halves of a recording together: the frames and
// the events, started and stopped as one thing. It is what the Record button
// drives, so the window and the command line produce identical takes.
package session

import (
	"os"
	"path/filepath"

	"github.com/Bilalmesk/onceover/internal/capture"
	"github.com/Bilalmesk/onceover/internal/events"
	"github.com/Bilalmesk/onceover/internal/model"
)

// Session is a recording in progress.
type Session struct {
	dir   string
	cap   *capture.GDSession
	ev    *events.Recorder
	start int64
}

// Start begins recording into dir.
func Start(dir, name string, fps int) (*Session, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	c, err := capture.StartGD(capture.GDOptions{Dir: dir, FPS: fps, Name: name})
	if err != nil {
		return nil, err
	}
	ev, err := events.Start(0, 0)
	if err != nil {
		_, _ = c.Stop()
		return nil, err
	}
	return &Session{dir: dir, cap: c, ev: ev, start: model.Now()}, nil
}

// Frames reports how much has been captured so far.
func (s *Session) Frames() int { return s.cap.Frames() }

// Stop ends the recording, writes the events and returns the take.
func (s *Session) Stop() (*model.Take, error) {
	evs := s.ev.Stop()
	if err := model.SaveEvents(filepath.Join(s.dir, "events.jsonl"), evs); err != nil {
		return nil, err
	}
	return s.cap.Stop()
}
