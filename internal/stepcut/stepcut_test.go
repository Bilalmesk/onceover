package stepcut

import (
	"math"
	"testing"
)

const vw, vh = 1600, 900

func actions() []Action {
	return []Action{
		{N: 1, Title: `Click "New invoice"`, From: 1000, To: 1600, X: 1495, Y: 90, Rect: [4]int{1431, 70, 129, 40}},
		{N: 2, Title: `Type "Acme Studios"`, From: 3000, To: 4200, X: 591, Y: 275, Rect: [4]int{321, 255, 540, 40}},
		{N: 3, Title: `Click "Save"`, From: 9000, To: 9400, X: 1454, Y: 820, Rect: [4]int{1390, 800, 140, 40}},
	}
}

// The shots have to tile the time: no gap, no overlap, in order. A renderer
// that looks a frame up must always find exactly one.
func TestShotsTileTheTime(t *testing.T) {
	shots := Build(actions(), vw, vh, Options{})
	if len(shots) < 5 {
		t.Fatalf("expected context and step shots, got %d: %+v", len(shots), shots)
	}
	for i := 1; i < len(shots); i++ {
		if shots[i].From != shots[i-1].To {
			t.Fatalf("shot %d starts at %d, the one before ends at %d", i, shots[i].From, shots[i-1].To)
		}
	}
	if shots[0].Step != 0 {
		t.Fatalf("the video should open on context, not on a step: %+v", shots[0])
	}
	for _, s := range shots {
		if s.To <= s.From {
			t.Fatalf("empty shot %+v", s)
		}
	}
}

// A step is still: its crop does not change across the shot, and it is not the
// whole frame unless the whole frame is the only honest framing.
func TestAStepIsOneHeldCrop(t *testing.T) {
	shots := Build(actions(), vw, vh, Options{})
	step := 0
	for _, s := range shots {
		if s.Step == 0 {
			if s.Rect != [4]int{0, 0, vw, vh} {
				t.Fatalf("context shot is not the whole frame: %+v", s)
			}
			continue
		}
		step++
		if s.Rect[2] >= vw || s.Rect[3] >= vh {
			t.Fatalf("step %d was not framed at all: %+v", s.Step, s.Rect)
		}
		if s.Title == "" {
			t.Fatalf("step %d has no title to caption", s.Step)
		}
	}
	if step != len(actions()) {
		t.Fatalf("%d step shots for %d actions", step, len(actions()))
	}
}

// A shot never runs into the next action: the next step must not be shown
// inside the previous step's frame.
func TestAShotStopsBeforeTheNextStep(t *testing.T) {
	acts := actions()
	acts[1].From = 1900 // closer than the tail would like
	shots := Build(acts, vw, vh, Options{})
	for i, s := range shots {
		if s.Step == 0 {
			continue
		}
		for j := i + 1; j < len(shots); j++ {
			if shots[j].Step == 0 {
				continue
			}
			if shots[j].From < s.To {
				t.Fatalf("step %d runs to %d, step %d starts at %d", s.Step, s.To, shots[j].Step, shots[j].From)
			}
			break
		}
	}
}

// The crop is the frame's own shape, inside the frame, and never tighter than
// the zoom limit: a stretched or over-zoomed step looks like a mistake.
func TestTheCropIsAFrameShapedWindowInsideTheFrame(t *testing.T) {
	for _, a := range actions() {
		r := Crop(a, vw, vh, Options{})
		x, y, w, h := r[0], r[1], r[2], r[3]
		if x < 0 || y < 0 || x+w > vw || y+h > vh {
			t.Fatalf("%v is outside the %dx%d frame", r, vw, vh)
		}
		if got, want := float64(w)/float64(h), float64(vw)/float64(vh); math.Abs(got-want) > 0.02 {
			t.Fatalf("%v has aspect %.3f, the frame is %.3f", r, got, want)
		}
		if float64(vw)/float64(w) > 2.2+0.01 {
			t.Fatalf("%v zooms %.2fx, past the limit", r, float64(vw)/float64(w))
		}
	}
	// A control at the very edge still gives a window inside the frame.
	edge := Action{N: 1, From: 0, To: 500, X: 1590, Y: 890, Rect: [4]int{1500, 860, 100, 40}}
	r := Crop(edge, vw, vh, Options{})
	if r[0]+r[2] > vw || r[1]+r[3] > vh {
		t.Fatalf("an edge control framed outside the frame: %v", r)
	}
}

// A click with no control rectangle still gets a sensible frame around the
// pointer, because the optical path and the demo have no tree to ask.
func TestAPointerAloneStillFrames(t *testing.T) {
	a := Action{N: 1, From: 0, To: 400, X: 800, Y: 450}
	r := Crop(a, vw, vh, Options{})
	if r[2] <= 0 || r[3] <= 0 || r[2] >= vw {
		t.Fatalf("a pointer alone framed nothing: %v", r)
	}
	if a.X < r[0] || a.X > r[0]+r[2] || a.Y < r[1] || a.Y > r[1]+r[3] {
		t.Fatalf("the pointer %d,%d is outside its own frame %v", a.X, a.Y, r)
	}
}

func TestAtFindsTheShotCoveringTheMoment(t *testing.T) {
	shots := Build(actions(), vw, vh, Options{})
	for _, s := range shots {
		got, ok := At(shots, s.From)
		if !ok || got != s {
			t.Fatalf("at %d: got %+v (%v), want %+v", s.From, got, ok, s)
		}
	}
	if _, ok := At(shots, shots[len(shots)-1].To+1); ok {
		t.Fatal("a moment past the last shot found one")
	}
}

// The clip may not open on a window that is not the take's, whatever the
// arithmetic says: a shot that would start before the window came to the front
// starts at the front instead.
func TestTheWindowBoundClampsTheFirstShot(t *testing.T) {
	acts := []Action{{N: 1, From: 2200, To: 2400, Rect: [4]int{100, 100, 200, 40}}}
	shots := Build(acts, 1600, 900, Options{WindowFrom: 2000})
	if len(shots) == 0 {
		t.Fatal("no shots")
	}
	if shots[0].From != 2000 {
		t.Fatalf("the first shot starts at %d ms, want the window's 2000", shots[0].From)
	}
	// And with no evidence the arithmetic is unchanged.
	shots = Build(acts, 1600, 900, Options{})
	if shots[0].From != 2200-480 {
		t.Fatalf("without a window bound the shot starts at %d ms, want 1720", shots[0].From)
	}
}

// The card's pixel budget, both sides of it: a crop that would be blown up past
// the limit is widened instead, and a crop already inside the budget is left
// exactly where the framing put it. The second case is the one that catches a
// cap applied to everything.
func TestCropWidensPastTheCardBudgetAndLeavesTheRestAlone(t *testing.T) {
	// A 686-pixel-wide window drawn into a 684-pixel-wide card: the card is the
	// window at 1:1, so a step that pushes in is always an enlargement.
	const vw, vh, cardW = 686, 492, 684
	opt := Options{CardWidth: cardW}
	opt.defaults()

	tight := Action{N: 1, X: 300, Y: 200, Rect: [4]int{280, 190, 40, 24}}
	got := Crop(tight, vw, vh, opt)
	want := int(float64(cardW) / MaxUpscale)
	if got[2] < want {
		t.Fatalf("a tight crop is %d wide, which would be enlarged past %.1fx to fill a %d card; wanted at least %d",
			got[2], MaxUpscale, cardW, want)
	}
	if scale := float64(cardW) / float64(got[2]); scale > MaxUpscale+0.001 {
		t.Fatalf("the crop is still enlarged %.2fx", scale)
	}

	// A wide control is inside the budget already and must not be touched: the
	// crop with the budget and the crop without it are the same rectangle.
	wide := Action{N: 2, X: 300, Y: 200, Rect: [4]int{100, 100, 500, 300}}
	capped := Crop(wide, vw, vh, opt)
	uncapped := Crop(wide, vw, vh, Options{})
	if capped != uncapped {
		t.Fatalf("a crop already inside the budget was changed: %v with the budget, %v without", capped, uncapped)
	}
}
