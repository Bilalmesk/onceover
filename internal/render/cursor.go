package render

import (
	"math"

	"github.com/Bilalmesk/onceover/internal/model"
)

// Track is the pointer path, smoothed. Raw move samples arrive at whatever
// rate the operating system gives them, with jitter from the device; drawing
// them directly looks nervous, so the track is resampled and filtered.
type Track struct {
	dt     float64
	xs, ys []float64
	vis    []bool
	dur    float64
}

// BuildTrack resamples the pointer to 120 Hz and removes device jitter.
func BuildTrack(evs []model.Event, durMs float64) *Track {
	const hz = 120.0
	t := &Track{dt: 1000 / hz, dur: durMs}
	n := int(durMs/t.dt) + 2
	if n < 2 {
		n = 2
	}
	t.xs = make([]float64, n)
	t.ys = make([]float64, n)
	t.vis = make([]bool, n)

	var x, y float64
	var have bool
	ei := 0
	for i := 0; i < n; i++ {
		ms := float64(i) * t.dt
		for ei < len(evs) && float64(evs[ei].T) <= ms {
			e := evs[ei]
			if (e.Type == "move" || e.Type == "click" || e.Type == "drag" || e.Type == "scroll") && (e.X != 0 || e.Y != 0) {
				x, y, have = float64(e.X), float64(e.Y), true
			}
			ei++
		}
		t.xs[i], t.ys[i] = x, y
		t.vis[i] = have
	}
	// Forward-backward exponential smoothing, twice.
	alpha := 1 - math.Exp(-t.dt/55.0)
	smooth := func(v []float64) []float64 {
		f := make([]float64, len(v))
		cur := v[0]
		for i := range v {
			cur += alpha * (v[i] - cur)
			f[i] = cur
		}
		b := make([]float64, len(v))
		cur = f[len(f)-1]
		for i := len(f) - 1; i >= 0; i-- {
			cur += alpha * (f[i] - cur)
			b[i] = cur
		}
		return b
	}
	t.xs = smooth(smooth(t.xs))
	t.ys = smooth(smooth(t.ys))
	return t
}

// At returns the pointer position at a source timestamp.
func (t *Track) At(ms float64) (float64, float64, bool) {
	if len(t.xs) == 0 {
		return 0, 0, false
	}
	f := ms / t.dt
	i := int(f)
	if i < 0 {
		i = 0
	}
	if i >= len(t.xs)-1 {
		i = len(t.xs) - 2
	}
	fr := math.Max(0, math.Min(1, f-float64(i)))
	return t.xs[i] + (t.xs[i+1]-t.xs[i])*fr, t.ys[i] + (t.ys[i+1]-t.ys[i])*fr, t.vis[i]
}

// Clicks lists every click with its position and time.
func Clicks(evs []model.Event) []model.Event {
	var out []model.Event
	for _, e := range evs {
		if e.Type == "click" {
			out = append(out, e)
		}
	}
	return out
}
