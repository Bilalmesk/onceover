package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Bilalmesk/onceover/internal/model"
)

// A build starts only over a take whose events are on disk and not empty. The
// failure this catches is the one that cost a Windows run: a take whose events
// were never written, which used to surface as a missing file in the middle of
// a stage rather than as one line at the start.
func TestBuildRefusesATakeWithNoEvents(t *testing.T) {
	dir := t.TempDir()
	take := model.Take{Name: "empty", Width: 640, Height: 420, FPS: 24, DurationM: 1000, Start: 1000}
	b, _ := json.Marshal(take)
	if err := os.WriteFile(filepath.Join(dir, "take.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := buildTake(dir, buildOptions{Quiet: true, NoOCR: true, Only: "guide"})
	if err == nil {
		t.Fatal("a take with no events built without complaint")
	}
	if !strings.Contains(err.Error(), "events.jsonl is empty") {
		t.Fatalf("the error does not name the cause: %v", err)
	}
}
