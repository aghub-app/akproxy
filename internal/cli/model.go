package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"akproxy/internal/desktop"
)

var errNoModel = errors.New("no default model selected")

func decodeModelID(body []byte) (string, error) {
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

func modelLockPath(path string) string {
	return filepath.Join(filepath.Dir(path), ".cli.json.lock")
}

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
	return decodeModelID(body)
}

// WriteModelID atomically stores the selected default model in cli.json while
// holding the per-directory .cli.json.lock file lock.
func WriteModelID(path, id string) error {
	return WriteModelIDContext(context.Background(), path, id)
}

// WriteModelIDContext atomically stores the selected default model in cli.json
// with cancellable lock acquisition.
func WriteModelIDContext(ctx context.Context, path, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errNoModel
	}
	if ctx != nil && ctx.Err() != nil {
		return interruptedError(ctx.Err())
	}
	unlock, err := acquireFileLockContext(ctx, modelLockPath(path))
	if err != nil {
		if isInterruptError(err) {
			return err
		}
		return wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigWrite, "", "", map[string]string{"resource": "model"}, err),
			OutcomeUnchanged,
		)
	}
	defer unlock()
	if ctx != nil && ctx.Err() != nil {
		return interruptedError(ctx.Err())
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
// zero writes when absent).
func ClearModelID(path string) (existed bool, previous string, err error) {
	return ClearModelIDContext(context.Background(), path)
}

// ClearModelIDContext removes cli.json if it is a regular readable file
// (idempotent, zero writes when absent), serialized with WriteModelIDContext
// via cancellable .cli.json.lock and verified with os.SameFile.
func ClearModelIDContext(ctx context.Context, path string) (existed bool, previous string, err error) {
	if _, preErr := os.Lstat(path); errors.Is(preErr, os.ErrNotExist) {
		return false, "", nil
	}
	if ctx != nil && ctx.Err() != nil {
		return false, "", interruptedError(ctx.Err())
	}
	unlock, lockErr := acquireFileLockContext(ctx, modelLockPath(path))
	if lockErr != nil {
		if isInterruptError(lockErr) {
			return false, "", lockErr
		}
		return false, "", wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigWrite, "", "", map[string]string{"resource": "model"}, lockErr),
			OutcomeUnchanged,
		)
	}
	defer unlock()
	if ctx != nil && ctx.Err() != nil {
		return false, "", interruptedError(ctx.Err())
	}

	lstatInfo, statErr := os.Lstat(path)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return false, "", nil
		}
		return false, "", wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", map[string]string{"resource": "model"}, statErr),
			OutcomeUnchanged,
		)
	}
	if !lstatInfo.Mode().IsRegular() {
		return false, "", wrapWithOutcome(
			desktop.NewAppError(desktop.ErrCodeConfigWrite, "", "", map[string]string{"resource": "model"}),
			OutcomeUnchanged,
		)
	}

	f, openErr := os.Open(path)
	if openErr != nil {
		if errors.Is(openErr, os.ErrNotExist) {
			return false, "", nil
		}
		return false, "", wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", map[string]string{"resource": "model"}, openErr),
			OutcomeUnchanged,
		)
	}
	fStatInfo, fStatErr := f.Stat()
	if fStatErr != nil {
		_ = f.Close()
		return false, "", wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", map[string]string{"resource": "model"}, fStatErr),
			OutcomeUnchanged,
		)
	}
	if !os.SameFile(lstatInfo, fStatInfo) || !fStatInfo.Mode().IsRegular() {
		_ = f.Close()
		return false, "", wrapWithOutcome(
			desktop.NewAppError(desktop.ErrCodeConfigWrite, "", "", map[string]string{"resource": "model"}),
			OutcomeUnchanged,
		)
	}
	body, readErr := io.ReadAll(f)
	closeErr := f.Close()
	if readErr != nil {
		return false, "", wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", map[string]string{"resource": "model"}, readErr),
			OutcomeUnchanged,
		)
	}
	if closeErr != nil {
		return false, "", wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", map[string]string{"resource": "model"}, closeErr),
			OutcomeUnchanged,
		)
	}
	if prev, decErr := decodeModelID(body); decErr == nil {
		previous = prev
	}

	if ctx != nil && ctx.Err() != nil {
		return false, "", interruptedError(ctx.Err())
	}
	finalInfo, finalErr := os.Lstat(path)
	if finalErr != nil {
		if errors.Is(finalErr, os.ErrNotExist) {
			return false, "", nil
		}
		return false, "", wrapWithOutcome(
			desktop.WrapAppError(desktop.ErrCodeConfigRead, "", "", map[string]string{"resource": "model"}, finalErr),
			OutcomeUnchanged,
		)
	}
	if !os.SameFile(lstatInfo, finalInfo) || !finalInfo.Mode().IsRegular() {
		return false, "", wrapWithOutcome(
			desktop.NewAppError(desktop.ErrCodeConfigWrite, "", "", map[string]string{"resource": "model"}),
			OutcomeUnchanged,
		)
	}

	if rmErr := os.Remove(path); rmErr != nil {
		if errors.Is(rmErr, os.ErrNotExist) {
			return false, "", nil
		}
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
