package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

func (r *Runtime) prepareProjectionLocked() (*fsnotify.Watcher, *config.Config, error) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, nil, err
	}
	if err := watcher.Add(filepath.Dir(r.paths.Config)); err != nil {
		watcher.Close()
		return nil, nil, err
	}
	dir, err := os.MkdirTemp("", "akproxy-*")
	if err != nil {
		watcher.Close()
		return nil, nil, err
	}
	r.effectivePath = filepath.Join(dir, "effective.yaml")
	cfg, err := r.reloadLocked()
	if err != nil {
		r.closeProjectionLocked(watcher, r.effectivePath)
		return nil, nil, err
	}
	return watcher, cfg, nil
}

func (r *Runtime) closeProjectionLocked(watcher *fsnotify.Watcher, path string) {
	watcher.Close()
	os.RemoveAll(filepath.Dir(path))
	if r.effectivePath == path {
		r.effectivePath = ""
	}
}

func (r *Runtime) reloadLocked() (*config.Config, error) {
	data, cfg, file, upgraded, err := r.projectWithSourcesLocked()
	if err != nil {
		return nil, err
	}
	if !upgraded {
		return cfg, writeAtomic(r.effectivePath, data)
	}
	previous, err := os.ReadFile(r.sourcesPath())
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	prevCache := r.legacySources
	if err := r.saveSourcesLocked(file); err != nil {
		return nil, err
	}
	if err := writeAtomic(r.effectivePath, data); err != nil {
		r.legacySources = prevCache
		if previous == nil {
			return nil, errors.Join(err, os.Remove(r.sourcesPath()))
		}
		return nil, errors.Join(err, writeAtomic(r.sourcesPath(), previous))
	}
	return cfg, nil
}

// Watch the parent so an editor's rename does not detach the watch.
func (r *Runtime) watchConfig(ctx context.Context, w *fsnotify.Watcher) {
	timer := time.NewTimer(0)
	timer.Stop()
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-w.Events:
			if !ok {
				return
			}
			if ev.Name == r.paths.Config {
				timer.Reset(120 * time.Millisecond)
			}
		case _, ok := <-w.Errors:
			if !ok {
				return
			}
			timer.Reset(120 * time.Millisecond)
		case <-timer.C:
			r.editMu.Lock()
			if ctx.Err() == nil {
				// Invalid external edits leave the previous projection serving requests.
				_, _ = r.reloadLocked()
			}
			r.editMu.Unlock()
		}
	}
}
