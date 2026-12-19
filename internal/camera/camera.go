// Package camera decides where to look. Given the event stream it produces a
// continuous crop rectangle over the source video: mostly the whole screen,
// pushing in on the thing being clicked, gliding rather than snapping.
//
// The path is built as a desired-state signal (zoom and centre at 60 Hz) and
// then smoothed forward and backward with an exponential filter, which removes
// the snap without adding lag.
package camera

import (
	"math"
	"sort"

	"github.com/Bilalmesk/onceover/internal/model"
)

// Rect is a crop in source pixels.
type Rect struct {
	X, Y, W, H float64
}

// Center returns the rect's midpoint.
func (r Rect) Center() (float64, float64) { return r.X + r.W/2, r.Y + r.H/2 }

// Options tune the motion. Zero values fall back to the defaults.
type Options struct {
	SampleHz   float64
	SmoothMs   float64 // filter time constant
	MaxZoom    float64
	HoldBefore float64 // zoom starts this long before the click
	HoldAfter  float64 // and holds this long after
	Pad        float64 // padding around the region of interest, source px
}

func (o *Options) defaults() {
	if o.SampleHz == 0 {
		o.SampleHz = 60
	}
	if o.SmoothMs == 0 {
		o.SmoothMs = 300
	}
	if o.MaxZoom == 0 {
		o.MaxZoom = 2.3
	}
	if o.HoldBefore == 0 {
		o.HoldBefore = 340
	}
	if o.HoldAfter == 0 {
		o.HoldAfter = 1150
	}
	if o.Pad == 0 {
		o.Pad = 170
	}
}

// Cam is a resolved camera path.
type Cam struct {
	vw, vh   float64
	dt       float64
	cx, cy   []float64
	logz     []float64
	maxZoom  float64
	duration float64
}

// Moment is one place worth looking at.
type Moment struct {
	T    float64 // source ms
	X, Y float64 // centre of interest
	Zoom float64
}

// Build derives the path.
func Build(evs []model.Event, vw, vh int, durMs float64, o Options) *Cam {
	o.defaults()
	c := &Cam{vw: float64(vw), vh: float64(vh), dt: 1000 / o.SampleHz, maxZoom: o.MaxZoom, duration: durMs}
	n := int(durMs/c.dt) + 2
	if n < 2 {
		n = 2
	}

	cursorX, cursorY := c.vw/2, c.vh/2
	lz := make([]float64, n)
	wantZ := make([]float64, n)
	wantX := make([]float64, n)
	wantY := make([]float64, n)
	for i := range wantZ {
		wantZ[i] = 1
		wantX[i] = c.vw / 2
		wantY[i] = c.vh / 2
	}

	moments := Moments(evs, vw, vh, o)
	ei := 0
	for i := 0; i < n; i++ {
		t := float64(i) * c.dt
		// Advance the pointer to the last move at or before t.
		for ei < len(evs) && float64(evs[ei].T) <= t {
			e := evs[ei]
			if e.Type == "move" || e.Type == "click" || e.Type == "scroll" || e.Type == "drag" {
				if e.X != 0 || e.Y != 0 {
					cursorX, cursorY = float64(e.X), float64(e.Y)
				}
			}
			ei++
		}
		// Follow the pointer, softly: at full zoom-out the clamp holds the
		// frame still anyway.
		wantX[i], wantY[i] = cursorX, cursorY
		for _, m := range moments {
			d := t - m.T
			if d < -o.HoldBefore || d > o.HoldAfter {
				continue
			}
			// Ramp in over 260 ms, hold, ramp out over 420 ms.
			w := 1.0
			if d < 0 {
				w = smoothstep((d + o.HoldBefore) / 260)
			} else if d > o.HoldAfter-420 {
				w = 1 - smoothstep((d-(o.HoldAfter-420))/420)
			}
			if w <= 0 {
				continue
			}
			z := 1 + (m.Zoom-1)*w
			if z > wantZ[i] {
				wantZ[i] = z
				wantX[i] = cursorX + (m.X-cursorX)*w
				wantY[i] = cursorY + (m.Y-cursorY)*w
			}
		}
	}

	// Zoom-out holds should centre the frame.
	for i := range wantZ {
		if wantZ[i] <= 1.001 {
			wantX[i], wantY[i] = c.vw/2, c.vh/2
		}
		lz[i] = math.Log(wantZ[i])
	}

	alpha := 1 - math.Exp(-c.dt/o.SmoothMs)
	fwd := func(src []float64) []float64 {
		out := make([]float64, len(src))
		v := src[0]
		for i, s := range src {
			v += alpha * (s - v)
			out[i] = v
		}
		return out
	}
	bwd := func(src []float64) []float64 {
		out := make([]float64, len(src))
		v := src[len(src)-1]
		for i := len(src) - 1; i >= 0; i-- {
			v += alpha * (src[i] - v)
			out[i] = v
		}
		return out
	}
	// Two forward-backward passes: the second pass removes the small kink the
	// first leaves at the start and end of a ramp.
	pass2 := func(src []float64) []float64 { return bwd(fwd(bwd(fwd(src)))) }
	c.cx = pass2(wantX)
	c.cy = pass2(wantY)
	c.logz = pass2(lz)
	for i := range c.logz {
		c.logz[i] = math.Min(c.logz[i], math.Log(c.maxZoom))
	}
	return c
}

// Moments lists the places worth looking at, derived from clicks and typing.
func Moments(evs []model.Event, vw, vh int, o Options) []Moment {
	o.defaults()
	type cluster struct {
		t    float64
		x, y float64
		n    int
		minX float64
		maxX float64
		minY float64
		maxY float64
	}
	var cl []*cluster
	for _, e := range evs {
		if e.Type != "click" && e.Type != "type" && e.Type != "key" {
			continue
		}
		t := float64(e.T)
		x, y := float64(e.X), float64(e.Y)
		if x == 0 && y == 0 {
			continue
		}
		var last *cluster
		if len(cl) > 0 {
			last = cl[len(cl)-1]
		}
		if last != nil && t-last.t < 700 && math.Hypot(x-last.x, y-last.y) < 260 {
			last.t = t
			last.n++
			last.x, last.y = x, y
			last.minX, last.maxX = math.Min(last.minX, x), math.Max(last.maxX, x)
			last.minY, last.maxY = math.Min(last.minY, y), math.Max(last.maxY, y)
			continue
		}
		cl = append(cl, &cluster{t: t, x: x, y: y, n: 1, minX: x, maxX: x, minY: y, maxY: y})
	}
	sort.SliceStable(cl, func(i, j int) bool { return cl[i].t < cl[j].t })
	out := make([]Moment, 0, len(cl))
	for _, c := range cl {
		w := c.maxX - c.minX + 2*o.Pad
		h := c.maxY - c.minY + 2*o.Pad
		z := math.Min(float64(vw)/w, float64(vh)/h)
		z = math.Max(1.0, math.Min(o.MaxZoom, z))
		// A little tighter on a single click: the eye wants the control, not
		// the whole row.
		if c.n == 1 {
			z = math.Min(o.MaxZoom, z*1.18)
		}
		out = append(out, Moment{T: c.t, X: (c.minX + c.maxX) / 2, Y: (c.minY + c.maxY) / 2, Zoom: z})
	}
	return out
}

// At returns the crop for a source timestamp.
func (c *Cam) At(ms float64) Rect {
	f := ms / c.dt
	i := int(f)
	if i < 0 {
		i = 0
	}
	if i >= len(c.logz)-1 {
		i = len(c.logz) - 2
	}
	frac := math.Max(0, math.Min(1, f-float64(i)))
	cx := c.cx[i] + (c.cx[i+1]-c.cx[i])*frac
	cy := c.cy[i] + (c.cy[i+1]-c.cy[i])*frac
	lz := c.logz[i] + (c.logz[i+1]-c.logz[i])*frac
	z := math.Exp(lz)
	if z < 1 {
		z = 1
	}
	w := c.vw / z
	h := c.vh / z
	x := cx - w/2
	y := cy - h/2
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	if x+w > c.vw {
		x = c.vw - w
	}
	if y+h > c.vh {
		y = c.vh - h
	}
	return Rect{X: x, Y: y, W: w, H: h}
}

func smoothstep(t float64) float64 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	return t * t * (3 - 2*t)
}
