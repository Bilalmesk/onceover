package project

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/Bilalmesk/onceover/internal/model"
)

// Project is an open take on disk.
type Project struct {
	Dir    string
	Take   model.Take
	Events []model.Event // relative to the start of the capture, ms
}

// Open reads a take directory.
func Open(dir string) (*Project, error) {
	p := &Project{Dir: dir}
	b, err := os.ReadFile(filepath.Join(dir, "take.json"))
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &p.Take); err != nil {
		return nil, err
	}
	evs, err := model.LoadEvents(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		return nil, err
	}
	p.Events = model.Relative(evs, p.Take.Start, p.Take.DurationM)
	return p, nil
}

// Save writes take.json.
func (p *Project) Save() error {
	b, err := json.MarshalIndent(p.Take, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(p.Dir, "take.json"), append(b, '\n'), 0o644)
}

// Source is the captured video.
func (p *Project) Source() string { return filepath.Join(p.Dir, "source.mp4") }

// Out returns a path inside out/.
func (p *Project) Out(name string) string {
	d := filepath.Join(p.Dir, "out")
	_ = os.MkdirAll(d, 0o755)
	return filepath.Join(d, name)
}

// DurationMs is the capture length.
func (p *Project) DurationMs() float64 { return float64(p.Take.DurationM) }

// Activity returns the times of every event that means something happened.
func (p *Project) Activity() []float64 {
	out := make([]float64, 0, len(p.Events))
	for _, e := range p.Events {
		out = append(out, float64(e.T))
	}
	return out
}
