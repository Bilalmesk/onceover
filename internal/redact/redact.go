// Package redact hides what the person typed into a field. It is not a guess
// about what looks private: the recorder knows which fields received text and
// which of those the person marked sensitive, so the same rectangle is blurred
// in the video and in the guide.
package redact

import (
	"image"

	"github.com/Bilalmesk/onceover/internal/model"
)

// Span is one region to hide, active over a window of source time.
type Span struct {
	Start, End float64 // ms; End 0 means to the end of the take
	Rect       image.Rectangle
	// Whole hides the entire frame: used when a run was withheld and no
	// rectangle is known for it.
	Whole bool
}

// Spans derives the redactions from the event stream.
func Spans(evs []model.Event) []Span {
	var out []Span
	for i, e := range evs {
		if e.Type != "type" || !e.Sens {
			continue
		}
		r := image.Rect(0, 0, 0, 0)
		whole := false
		if len(e.Field) == 4 {
			r = image.Rect(e.Field[0], e.Field[1], e.Field[0]+e.Field[2], e.Field[1]+e.Field[3])
		} else {
			// No field geometry. The run was withheld because no tree named the
			// control, so there is no rectangle to blur and guessing one leaves
			// the text visible beside the guess: the whole frame is hidden
			// instead. A missing label costs a person ten seconds; a password in
			// a video cannot be taken back.
			whole = true
		}
		// The span begins when the run began. T is that moment in a take
		// recorded since the stamp was fixed, and Start is it in one recorded
		// before that, where T was the last keystroke and a blur starting there
		// left every frame of the typing itself showing what was typed.
		start := e.T
		if e.Start != 0 && e.Start < start {
			start = e.Start
		}
		// How long to hide it depends on why it was withheld, not on whether a
		// rectangle came with it.
		var end float64
		switch e.SensWhy {
		case "password":
			// The application masks the value itself once the typing stops, so
			// only the frames where the keystrokes are visible need covering:
			// the run, and a beat after it. The beat is counted from the last
			// keystroke, which the take records: counting it from where the run
			// began meant a run longer than the beat ended before its own last
			// character, and a mouse move on the way to the button inside that
			// window was enough to leave the tail of the password showing.
			runEnd := float64(e.T)
			if e.End > e.T {
				runEnd = float64(e.End)
			}
			end = runEnd + 1500
			if i+1 < len(evs) && float64(evs[i+1].T) > end {
				end = float64(evs[i+1].T)
			}
		default:
			// "no-control", "no-answer" and anything unstated: where the text
			// went is unknown, and if it went somewhere visible it stays
			// visible. So it is hidden until the screen changes - the next
			// click - or to the end of the take when nothing follows.
			for _, n := range evs[i+1:] {
				if n.Type == "click" {
					end = float64(n.T)
					break
				}
			}
		}
		out = append(out, Span{Start: float64(start), End: end, Rect: r, Whole: whole})
	}
	return out
}

// Blur applies every span active at time t, in place. Radius is in source
// pixels; it is scaled so the text is unreadable rather than merely soft.
func Blur(img *image.RGBA, spans []Span, t float64, radius int) {
	for _, s := range spans {
		if t < s.Start || (s.End > 0 && t > s.End) {
			continue
		}
		if s.Whole {
			BoxBlur(img, img.Bounds(), radius)
			continue
		}
		BoxBlur(img, s.Rect, radius)
	}
}

// BoxBlur blurs a rectangle in place with three box passes, which is close
// enough to a gaussian for text to be gone.
func BoxBlur(img *image.RGBA, r image.Rectangle, radius int) {
	if radius < 1 {
		radius = 1
	}
	r = r.Intersect(img.Bounds())
	if r.Empty() {
		return
	}
	w, h := r.Dx(), r.Dy()
	// Work on a copy of the region.
	tmp := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		src := img.Pix[(r.Min.Y+y)*img.Stride+r.Min.X*4:]
		copy(tmp.Pix[y*tmp.Stride:y*tmp.Stride+w*4], src[:w*4])
	}
	for pass := 0; pass < 3; pass++ {
		boxH(tmp, radius)
		boxV(tmp, radius)
	}
	for y := 0; y < h; y++ {
		dst := img.Pix[(r.Min.Y+y)*img.Stride+r.Min.X*4:]
		copy(dst[:w*4], tmp.Pix[y*tmp.Stride:y*tmp.Stride+w*4])
	}
}

func boxH(img *image.RGBA, radius int) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	tmp := make([]uint8, w*4)
	for y := 0; y < h; y++ {
		row := img.Pix[y*img.Stride:]
		var sum [4]int
		// Seed the window.
		for x := -radius; x <= radius; x++ {
			i := clamp(x, 0, w-1) * 4
			for c := 0; c < 4; c++ {
				sum[c] += int(row[i+c])
			}
		}
		n := 2*radius + 1
		for x := 0; x < w; x++ {
			for c := 0; c < 4; c++ {
				tmp[x*4+c] = uint8(sum[c] / n)
			}
			add := clamp(x+radius+1, 0, w-1) * 4
			rem := clamp(x-radius, 0, w-1) * 4
			for c := 0; c < 4; c++ {
				sum[c] += int(row[add+c]) - int(row[rem+c])
			}
		}
		copy(row[:w*4], tmp)
	}
}

func boxV(img *image.RGBA, radius int) {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	tmp := make([]uint8, h*4)
	for x := 0; x < w; x++ {
		var sum [4]int
		for y := -radius; y <= radius; y++ {
			i := clamp(y, 0, h-1)*img.Stride + x*4
			for c := 0; c < 4; c++ {
				sum[c] += int(img.Pix[i+c])
			}
		}
		n := 2*radius + 1
		for y := 0; y < h; y++ {
			for c := 0; c < 4; c++ {
				tmp[y*4+c] = uint8(sum[c] / n)
			}
			add := clamp(y+radius+1, 0, h-1)*img.Stride + x*4
			rem := clamp(y-radius, 0, h-1)*img.Stride + x*4
			for c := 0; c < 4; c++ {
				sum[c] += int(img.Pix[add+c]) - int(img.Pix[rem+c])
			}
		}
		for y := 0; y < h; y++ {
			copy(img.Pix[y*img.Stride+x*4:y*img.Stride+x*4+4], tmp[y*4:y*4+4])
		}
	}
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
