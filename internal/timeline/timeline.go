// Package timeline turns a capture into a watchable one: it finds the stretches
// where nothing happens and drops them, producing a monotonic map from output
// time back to source time.
//
// Cuts are only allowed in a gap that is empty of events and at least GuardMs
// away from any event, so the camera is settled and the frame barely changes
// across the cut. That is what makes a jump cut invisible.
package timeline

import "sort"

// Options tune the compression. Zero values fall back to the defaults.
type Options struct {
	IdleGapMs  float64 // a gap longer than this is idle
	IdleKeepMs float64 // keep this much at the start of the idle gap
	IdleTailMs float64 // keep this much at the end
	GuardMs    float64 // never cut closer than this to an event
	// From is where the take begins, in source milliseconds. A capture starts
	// when the encoder starts, which is not when the task does: whatever was on
	// screen before the first click belongs to nobody, and a clip that opens on
	// it opens on the wrong thing.
	From float64
}

func (o *Options) defaults() {
	if o.IdleGapMs == 0 {
		o.IdleGapMs = 1200
	}
	if o.IdleKeepMs == 0 {
		o.IdleKeepMs = 320
	}
	if o.IdleTailMs == 0 {
		o.IdleTailMs = 220
	}
	if o.GuardMs == 0 {
		o.GuardMs = 420
	}
}

// Seg is a kept stretch of source time.
type Seg struct {
	SrcStart float64
	SrcEnd   float64
	OutStart float64
}

// Map is the resulting source<-output correspondence.
type Map struct {
	Segs     []Seg
	Total    float64 // output duration, ms
	Duration float64 // source duration, ms
	Cut      float64 // ms removed
}

// Build derives the map from the times of every event in the capture.
func Build(activity []float64, durMs float64, o Options) *Map {
	o.defaults()
	ts := make([]float64, 0, len(activity)+2)
	for _, t := range activity {
		if t >= 0 && t <= durMs {
			ts = append(ts, t)
		}
	}
	sort.Float64s(ts)

	start := 0.0
	if o.From > 0 && o.From < durMs {
		start = o.From
	}

	// Candidate cuts, one per idle gap.
	type span struct{ a, b float64 }
	var cuts []span
	prev := start
	for _, t := range append(ts, durMs) {
		if t <= start {
			continue
		}
		gap := t - prev
		head := prev + o.IdleKeepMs
		tail := t - o.IdleTailMs
		if gap > o.IdleGapMs && tail-head > 2*o.GuardMs {
			// Pull the cut edges in so no cut lands near an event.
			a := head + o.GuardMs
			b := tail - o.GuardMs
			if b > a {
				cuts = append(cuts, span{a, b})
			}
		}
		prev = t
	}

	m := &Map{Duration: durMs}
	src, out := start, 0.0
	add := func(a, b float64) {
		if b-a < 1 {
			return
		}
		m.Segs = append(m.Segs, Seg{SrcStart: a, SrcEnd: b, OutStart: out})
		out += b - a
	}
	for _, c := range cuts {
		add(src, c.a)
		m.Cut += c.b - c.a
		src = c.b
	}
	add(src, durMs)
	m.Total = out
	if len(m.Segs) == 0 {
		m.Segs = []Seg{{SrcStart: start, SrcEnd: durMs, OutStart: 0}}
		m.Total = durMs
	}
	return m
}

// Src maps an output timestamp (ms) to a source timestamp (ms).
func (m *Map) Src(outMs float64) float64 {
	if outMs <= 0 {
		return m.Segs[0].SrcStart
	}
	lo, hi := 0, len(m.Segs)-1
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if m.Segs[mid].OutStart <= outMs {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	s := m.Segs[lo]
	d := outMs - s.OutStart
	if d > s.SrcEnd-s.SrcStart {
		d = s.SrcEnd - s.SrcStart
	}
	return s.SrcStart + d
}

// Out maps a source timestamp to the output timestamp where it appears, or -1
// if it was cut.
func (m *Map) Out(srcMs float64) float64 {
	for _, s := range m.Segs {
		if srcMs >= s.SrcStart && srcMs <= s.SrcEnd {
			return s.OutStart + (srcMs - s.SrcStart)
		}
	}
	return -1
}
