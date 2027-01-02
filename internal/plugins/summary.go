package plugins

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Summary is the complete public projection. Never embed Status or Metadata here.
type Summary struct {
	Package string `json:"package"`
	Version string `json:"version"`
	Enabled bool   `json:"enabled"`
	Loaded  bool   `json:"loaded"`
}

func readState(dir string) (*state, error) {
	b, err := os.ReadFile(filepath.Join(dir, "state.json"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	var disk state
	if err != nil || json.Unmarshal(b, &disk) != nil || disk.Version != 1 || len(disk.Salt) != 32 || disk.Prefer == nil {
		return nil, Storage
	}
	return &disk, nil
}

func SavedSummaries(dir string) ([]Summary, error) {
	disk, err := readState(dir)
	if err != nil {
		return nil, err
	}
	out := []Summary{}
	if disk != nil {
		for _, e := range disk.Entries {
			if !e.Removed {
				out = append(out, Summary{Package: e.Meta.Package, Version: e.Meta.Version, Enabled: !e.Off})
			}
		}
	}
	return out, nil
}

func (s *Service) Summaries() []Summary {
	items := s.Snapshot().installed
	out := make([]Summary, 0, len(items))
	for _, item := range items {
		out = append(out, Summary{item.Package, item.Version, item.Enabled, item.Loaded})
	}
	return out
}
