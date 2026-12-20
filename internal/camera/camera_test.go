package camera

import (
	"math"
	"testing"

	"github.com/Bilalmesk/onceover/internal/model"
)

func evs() []model.Event {
	return []model.Event{
		{T: 500, Type: "move", X: 200, Y: 200},
		{T: 1000, Type: "click", X: 1400, Y: 120, Button: 1},
		{T: 1600, Type: "move", X: 600, Y: 400},
		{T: 2400, Type: "click", X: 600, Y: 400, Button: 1},
		{T: 3000, Type: "type", X: 600, Y: 400, Text: "hello"},
		{T: 6000, Type: "click", X: 1500, Y: 850, Button: 1},
	}
}

func TestRectStaysInsideTheFrameAndKeepsAspect(t *testing.T) {
	c := Build(evs(), 1600, 900, 8000, Options{})
	for ms := 0.0; ms < 8000; ms += 16 {
		r := c.At(ms)
		if r.X < -0.01 || r.Y < -0.01 || r.X+r.W > 1600.01 || r.Y+r.H > 900.01 {
			t.Fatalf("rect outside the frame at %.0f: %+v", ms, r)
		}
		if a := r.W / r.H; math.Abs(a-1600.0/900.0) > 0.001 {
			t.Fatalf("aspect changed at %.0f: %.4f", ms, a)
		}
		if r.W > 1600.01 || r.W < 1600.0/2.31 {
			t.Fatalf("zoom out of range at %.0f: width %.1f", ms, r.W)
		}
	}
}

func TestZoomsOnTheClickAndPullsBack(t *testing.T) {
	c := Build(evs(), 1600, 900, 8000, Options{})
	atClick := c.At(1400)
	if atClick.W > 1000 {
		t.Fatalf("expected a push-in at the click, width %.0f", atClick.W)
	}
	cx, cy := atClick.Center()
	// The click is in the top-right corner, so the crop clamps against the
	// frame edge and the centre cannot sit exactly on it.
	if math.Abs(cx-1400) > 300 || math.Abs(cy-120) > 220 {
		t.Fatalf("camera did not move to the click: centre %.0f,%.0f", cx, cy)
	}
	// Long after the last action it should be back to the whole screen.
	if r := c.At(7900); r.W < 1400 {
		t.Fatalf("expected the camera to pull back after the action, width %.0f", r.W)
	}
}

func TestMotionIsContinuous(t *testing.T) {
	c := Build(evs(), 1600, 900, 8000, Options{})
	prev := c.At(0)
	prevX, prevY := prev.Center()
	for ms := 16.0; ms < 8000; ms += 16 {
		r := c.At(ms)
		x, y := r.Center()
		if step := math.Hypot(x-prevX, y-prevY); step > 40 {
			t.Fatalf("camera jumped %.1f px in 16 ms at %.0f", step, ms)
		}
		if d := math.Abs(r.W - prev.W); d > 40 {
			t.Fatalf("zoom jumped %.1f px in 16 ms at %.0f", d, ms)
		}
		prevX, prevY, prev = x, y, r
	}
}

func TestMomentsMergeNearbyClicks(t *testing.T) {
	ev := []model.Event{
		{T: 100, Type: "click", X: 500, Y: 300},
		{T: 350, Type: "click", X: 505, Y: 302},
		{T: 4000, Type: "click", X: 1200, Y: 700},
	}
	ms := Moments(ev, 1600, 900, Options{})
	if len(ms) != 2 {
		t.Fatalf("expected 2 moments, got %d", len(ms))
	}
}

// The camera moves; it never cuts. Two clicks far apart pull it between two
// shots, and every frame of that travel has to be a step, not a jump - a jump
// is what makes a clip read as differently-sized pieces spliced together.
func TestTheCameraNeverJumps(t *testing.T) {
	evs := []model.Event{
		{T: 200, Type: "focus", Title: "Invoice - Notepad"},
		{T: 800, Type: "click", X: 380, Y: 300, Title: "Invoice - Notepad"},
		{T: 1400, Type: "type", X: 380, Y: 300, Text: "INVOICE 4821"},
		{T: 2400, Type: "click", X: 60, Y: 40, Title: "Invoice - Notepad"},
	}
	cam := Build(evs, 640, 420, 4000, Options{})
	const fps = 24.0
	var ws []float64
	for ms := 0.0; ms < 4000; ms += 1000 / fps {
		ws = append(ws, cam.At(ms).W)
	}
	var d []float64
	for i := 1; i < len(ws); i++ {
		d = append(d, math.Abs(ws[i]-ws[i-1]))
	}
	if len(d) < 10 {
		t.Fatalf("only %d frames of camera path", len(d))
	}
	// A cut shows as one frame that travels much further than the frames either
	// side of it. A glide's neighbours are close to its own size.
	for i := 1; i < len(d)-1; i++ {
		near := math.Max(d[i-1], d[i+1])
		if d[i] > 3*near+0.5 {
			t.Fatalf("frame %d moves %.2fpx while its neighbours move %.2f and %.2f: that is a cut, not a glide",
				i, d[i], d[i-1], d[i+1])
		}
	}
}
