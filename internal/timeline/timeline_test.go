package timeline

import (
	"math"
	"testing"
)

func TestCutsIdleGapsAndKeepsTheRest(t *testing.T) {
	// Three actions, two long pauses between them.
	act := []float64{1000, 2000, 9000, 10000}
	m := Build(act, 12000, Options{})
	if m.Total >= m.Duration {
		t.Fatalf("nothing was cut: total %.0f duration %.0f", m.Total, m.Duration)
	}
	// 12s of capture with two pauses of 7s and 2s: only the part of a pause
	// beyond the keep-and-guard margins is dropped.
	if m.Cut < 4000 {
		t.Fatalf("cut too little: %.0f ms", m.Cut)
	}
	if m.Total > 8000 {
		t.Fatalf("cut too much: total %.0f ms", m.Total)
	}
	if m.Src(0) != 0 {
		t.Fatalf("start should map to 0, got %.1f", m.Src(0))
	}
	if got := m.Src(m.Total); math.Abs(got-m.Duration) > 1 {
		t.Fatalf("end should map to the end of the capture: got %.1f want %.1f", got, m.Duration)
	}
}

func TestSrcIsMonotonicAndContinuous(t *testing.T) {
	m := Build([]float64{500, 1500, 6000, 7000, 13000}, 15000, Options{})
	prev := -1.0
	for out := 0.0; out <= m.Total; out += 5 {
		s := m.Src(out)
		if s < prev {
			t.Fatalf("source time went backwards at out=%.0f: %.1f then %.1f", out, prev, s)
		}
		// A jump is allowed only where a cut starts a new segment: that is the
		// whole point of the map.
		if s-prev > 6 && prev >= 0 && !isSegStart(m, s) {
			t.Fatalf("jump of %.1f ms at out=%.0f that is not a cut", s-prev, out)
		}
		prev = s
	}
}

func isSegStart(m *Map, src float64) bool {
	for _, s := range m.Segs {
		if math.Abs(s.SrcStart-src) < 1 {
			return true
		}
	}
	return false
}

func TestNoActivityMeansNoCut(t *testing.T) {
	// A busy take with a sample every 200 ms has no idle gap to cut.
	var act []float64
	for t := 0.0; t < 5000; t += 200 {
		act = append(act, t)
	}
	m := Build(act, 5000, Options{})
	if math.Abs(m.Total-m.Duration) > 1 {
		t.Fatalf("expected nothing cut, total %.0f of %.0f", m.Total, m.Duration)
	}
}

func TestOutRoundTripsThroughSrc(t *testing.T) {
	m := Build([]float64{800, 3000, 9000}, 11000, Options{})
	for _, s := range m.Segs {
		mid := (s.SrcStart + s.SrcEnd) / 2
		out := m.Out(mid)
		if out < 0 {
			t.Fatalf("kept time %.0f reported as cut", mid)
		}
		if got := m.Src(out); math.Abs(got-mid) > 1 {
			t.Fatalf("round trip lost time: %.1f -> %.1f -> %.1f", mid, out, got)
		}
	}
}
