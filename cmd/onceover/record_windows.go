//go:build windows

package main

import (
	"github.com/Bilalmesk/onceover/internal/capture"
	"github.com/Bilalmesk/onceover/internal/model"
)

// recordTake captures the desktop through GDI.
func recordTake(dir, _ string, fps int, seconds float64, name string) (*model.Take, error) {
	return capture.RecordGD(capture.GDOptions{Dir: dir, FPS: fps, Seconds: seconds, Name: name})
}
