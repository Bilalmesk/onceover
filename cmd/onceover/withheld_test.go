package main

import (
	"testing"

	"github.com/Bilalmesk/onceover/internal/model"
)

func TestWithheldRunsCountsByReason(t *testing.T) {
	evs := []model.Event{
		{Type: "type", Text: "acme"},
		{Type: "type", Sens: true, SensWhy: "password"},
		{Type: "type", Sens: true, SensWhy: "no-control"},
		{Type: "type", Sens: true, SensWhy: "no-control"},
		{Type: "type", Sens: true},
	}
	n, why := withheldRuns(evs)
	if n != 4 {
		t.Fatalf("counted %d withheld runs, wanted 4", n)
	}
	want := "no-control 2, password 1, unstated 1"
	if why != want {
		t.Fatalf("reasons are %q, wanted %q", why, want)
	}
	if n, why := withheldRuns([]model.Event{{Type: "type", Text: "x"}}); n != 0 || why != "" {
		t.Fatalf("a take with nothing withheld reported %d, %q", n, why)
	}
}
