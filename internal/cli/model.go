package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// ReadModelID reads cli.json. A missing file, broken JSON, or blank id all
// mean the user has not chosen a model.
func ReadModelID(path string) (string, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", errNoModel
		}
		return "", err
	}
	var doc struct {
		Model struct {
			ID string `json:"id"`
		} `json:"model"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return "", errNoModel
	}
	id := strings.TrimSpace(doc.Model.ID)
	if id == "" {
		return "", errNoModel
	}
	return id, nil
}

// WriteModelID stores the one selected model in cli.json.
func WriteModelID(path, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errNoModel
	}
	body, err := json.Marshal(map[string]any{"model": map[string]string{"id": id}})
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".cli-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(append(body, '\n'))
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
