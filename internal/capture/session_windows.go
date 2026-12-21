//go:build windows

package capture

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/Bilalmesk/onceover/internal/model"
)

// GDSession is a capture that runs until it is told to stop, which is what the
// window needs: the person decides when the task is over, not a fixed length.
type GDSession struct {
	grabber *screenGrabber
	raw     *os.File
	rawPath string
	dir     string
	fps     int
	frames  int
	start   time.Time
	take    *model.Take
	stop    chan struct{}
	stopped chan struct{}
	err     error
	// lastHash is the frame just written, so a run of identical frames can be
	// noticed as it happens rather than found later in the video.
	lastHash uint64
	sameFrom int64 // ms into the take where the current run of identical frames began, -1 when none
	stalls   [][2]int64
}

// StartGD begins capturing. Stop finishes it.
func StartGD(o GDOptions) (*GDSession, error) {
	if o.FPS == 0 {
		o.FPS = 24
	}
	g, err := openGrabber(o.Region)
	if err != nil {
		return nil, err
	}
	w, h := g.Size()
	take := &model.Take{
		Name: o.Name, Width: w, Height: h, FPS: o.FPS,
		Start: model.Now(), OS: "windows", Source: "gdi-bitblt",
	}
	if err := writeTake(o.Dir, take); err != nil {
		g.Close()
		return nil, err
	}
	rawPath := filepath.Join(o.Dir, "frames.raw")
	raw, err := os.Create(rawPath)
	if err != nil {
		g.Close()
		return nil, err
	}
	s := &GDSession{
		grabber: g, raw: raw, rawPath: rawPath, dir: o.Dir, fps: o.FPS,
		start: time.Now(), take: take,
		stop: make(chan struct{}), stopped: make(chan struct{}), sameFrom: -1,
	}
	go s.loop()
	return s, nil
}

func (s *GDSession) loop() {
	defer close(s.stopped)
	for {
		select {
		case <-s.stop:
			return
		default:
		}
		elapsed := time.Since(s.start)
		want := int(elapsed.Seconds()*float64(s.fps)) + 1
		for s.frames < want {
			frame, err := s.grabber.Grab()
			if err != nil {
				s.err = err
				return
			}
			at := int64(float64(s.frames) / float64(s.fps) * 1000)
			h := frameHash(frame)
			// The screen can stop answering while the application is still
			// working. Once the frame has been the same for a moment, ask the
			// window to draw itself instead: on a session with no compositor
			// that is the only thing that shows what the person is doing.
			if h == s.lastHash && s.sameFrom >= 0 && at-s.sameFrom >= refreshMs {
				if s.grabber.Refresh(Foreground()) {
					h = frameHash(frame)
				}
			}
			if _, err := s.raw.Write(frame); err != nil {
				s.err = err
				return
			}
			s.note(h, at)
			s.frames++
		}
		next := s.start.Add(time.Duration(float64(s.frames) / float64(s.fps) * float64(time.Second)))
		if d := time.Until(next); d > time.Millisecond {
			time.Sleep(d - time.Millisecond)
		} else {
			time.Sleep(time.Millisecond)
		}
	}
}

const (
	// stallMs is how long the picture may stay identical before the take
	// records it. A caret blink is shorter than this; a screen that has stopped
	// changing while somebody types is longer.
	stallMs = 750
	// refreshMs is how long it may stay identical before the window is asked to
	// draw itself. Short enough that the typing is still there to be seen.
	refreshMs = 250
)

// frameHash is a cheap fingerprint of a frame: the same screen twice is the
// same bytes, and the loop has to notice that at the rate it grabs.
func frameHash(frame []byte) uint64 {
	var h uint64 = 1469598103934665603
	for _, b := range frame {
		h ^= uint64(b)
		h *= 1099511628211
	}
	return h
}

// noteFrame watches for the capture handing back the same frame over and over.
//
// It happens: a window that is not being composited, a session without a
// visible desktop, or a BitBlt that returns the last composed surface. Nine
// tenths of a second of still while eleven characters were typed is a clip
// that shows a field filling in at the end, and no check can recover from it -
// so the take records where it happened.
func (s *GDSession) note(h uint64, at int64) {
	if h == s.lastHash {
		if s.sameFrom < 0 {
			s.sameFrom = at
		}
		return
	}
	if s.sameFrom >= 0 && at-s.sameFrom >= stallMs {
		s.stalls = append(s.stalls, [2]int64{s.sameFrom, at})
	}
	s.sameFrom = -1
	s.lastHash = h
}

// Frames reports how many frames have been written so far.
func (s *GDSession) Frames() int { return s.frames }

// Stop ends the capture, encodes source.mp4 and returns the take.
func (s *GDSession) Stop() (*model.Take, error) {
	close(s.stop)
	<-s.stopped
	s.grabber.Close()
	if err := s.raw.Close(); err != nil {
		return nil, err
	}
	if s.err != nil {
		return nil, s.err
	}
	if s.frames == 0 {
		return nil, errors.New("captured no frames")
	}
	if err := encodeRaw(s.rawPath, filepath.Join(s.dir, "source.mp4"), s.take.Width, s.take.Height, s.fps); err != nil {
		return nil, err
	}
	_ = os.Remove(s.rawPath)
	s.take.DurationM = int64(float64(s.frames) / float64(s.fps) * 1000)
	// A run still open when the take stopped is a stall to the end of it.
	if s.sameFrom >= 0 && s.take.DurationM-s.sameFrom >= stallMs {
		s.stalls = append(s.stalls, [2]int64{s.sameFrom, s.take.DurationM})
	}
	s.take.Stalls = s.stalls
	for _, st := range s.stalls {
		fmt.Printf("capture: the screen did not change for %.2fs from %.2fs\n",
			float64(st[1]-st[0])/1000, float64(st[0])/1000)
	}
	if err := writeTake(s.dir, s.take); err != nil {
		return nil, err
	}
	return s.take, nil
}

// RecordGD is the fixed-length form, used by the self-test.
func RecordGD(o GDOptions) (*model.Take, error) {
	s, err := StartGD(o)
	if err != nil {
		return nil, err
	}
	time.Sleep(time.Duration(o.Seconds * float64(time.Second)))
	if s.frames == 0 {
		// Give the loop a moment to produce at least one frame on a slow start.
		time.Sleep(300 * time.Millisecond)
	}
	if s.frames == 0 {
		_, _ = s.Stop()
		return nil, fmt.Errorf("no frames captured in %.1fs", o.Seconds)
	}
	return s.Stop()
}
