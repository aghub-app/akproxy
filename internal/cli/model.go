package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"akproxy/internal/desktop"
)

var errNoModel = errors.New("no default model selected")

// ReadModelID reads cli.json. A missing file, broken JSON, or blank id all
// mean the user has not chosen a model.
func ReadModelID(path string) (string, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", errNoModel
		}
		return "", wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", map[string]string{"resource": "model"}, err),
			OutcomeUnchanged,
		)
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

// WriteModelID atomically stores the selected default model in cli.json.
func WriteModelID(path, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errNoModel
	}
	doc := struct {
		Model struct {
			ID string `json:"id"`
		} `json:"model"`
	}{}
	doc.Model.ID = id
	body, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigWrite, "", "", map[string]string{"resource": "model"}, err),
			OutcomeUnchanged,
		)
	}
	if err := writeFileAtomic(path, append(body, '\n')); err != nil {
		return wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigWrite, "", "", map[string]string{"resource": "model"}, err),
			OutcomeUnchanged,
		)
	}
	return nil
}

// ClearModelID removes cli.json if it is a regular readable file (idempotent,
// zero writes when absent). Directories, non-regular entries, and unreadable
// files are never deleted.
func ClearModelID(path string) (existed bool, previous string, err error) {
	info, statErr := os.Lstat(path)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return false, "", nil
		}
		return false, "", wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", map[string]string{"resource": "model"}, statErr),
			OutcomeUnchanged,
		)
	}
	if !info.Mode().IsRegular() {
		return false, "", wrapWithOutcome(
			desktop.NewAppError(desktop.ErrCodeConfigWrite, "", "", map[string]string{"resource": "model"}),
			OutcomeUnchanged,
		)
	}
	prev, readErr := ReadModelID(path)
	if readErr != nil && !errors.Is(readErr, errNoModel) {
		return false, "", readErr
	}
	if readErr == nil {
		previous = prev
	}
	if rmErr := os.Remove(path); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
		return false, "", wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigWrite, "", "", map[string]string{"resource": "model"}, rmErr),
			OutcomeUnchanged,
		)
	}
	return true, previous, nil
}

func writeFileAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".akproxy-cli-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
