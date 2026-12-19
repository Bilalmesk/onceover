package capture

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/Bilalmesk/onceover/internal/model"
)

func jsonMarshal(v any) ([]byte, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// writeTake saves take.json, which both capture backends produce.
func writeTake(dir string, t *model.Take) error {
	b, err := jsonMarshal(t)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "take.json"), b, 0o644)
}
