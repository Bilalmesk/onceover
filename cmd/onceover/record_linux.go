//go:build linux

package main

import (
	"github.com/Bilalmesk/onceover/internal/capture"
	"github.com/Bilalmesk/onceover/internal/model"
)

// recordTake captures the display. On Linux, for development, that is the Xvfb
// framebuffer: a real capture of a real display, just a virtual one.
func recordTake(dir, fbdir string, fps int, seconds float64, name string) (*model.Take, error) {
	return capture.RecordFB(capture.FBOptions{Dir: dir, FBDir: fbdir, FPS: fps, Seconds: seconds, Name: name})
}
