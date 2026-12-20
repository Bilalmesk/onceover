package render

import (
	"math"
	"testing"

	"github.com/Bilalmesk/onceover/internal/camera"
)

// The opening frame has to be the whole window: a clip that starts in the
// middle of the push-in looks like a differently-sized piece was spliced on.
func TestClipOpensOnTheWholeWindow(t *testing.T) {
	zoomed := camera.Rect{X: 100, Y: 60, W: 400, H: 300}
	r := openWide(zoomed, 0, 640, 420)
	if r.X != 0 || r.Y != 0 || r.W != 640 || r.H != 420 {
		t.Fatalf("first frame is %v, want the whole 640x420 window", r)
	}
	if got := openWide(zoomed, OpenWideMs, 640, 420); got != zoomed {
		t.Fatalf("after the opening beat the camera must be untouched: %v", got)
	}
	// It has to move, not cut: every step between the two is small and the
	// centre travels in a straight line from the window's centre to the shot's.
	prev := openWide(zoomed, 0, 640, 420)
	for ms := 0.0; ms <= OpenWideMs; ms += 10 {
		cur := openWide(zoomed, ms, 640, 420)
		if d := math.Abs(cur.W - prev.W); d > 12 {
			t.Fatalf("the opening jumps %.1fpx wide at %.0fms", d, ms)
		}
		prev = cur
	}
	c0, _ := openWide(zoomed, 0, 640, 420).Center()
	c1, _ := zoomed.Center()
	mid, _ := openWide(zoomed, OpenWideMs/2, 640, 420).Center()
	if math.Abs(mid-(c0+c1)/2) > 8 {
		t.Fatalf("the opening centre is not on the way from %v to %v: %.1f", c0, c1, mid)
	}
}
