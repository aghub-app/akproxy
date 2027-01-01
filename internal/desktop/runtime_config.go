package desktop

import (
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

// ServiceSettings returns the 服务 page.
func (r *Runtime) ServiceSettings() (ServiceSettings, error) {
	cfg, err := loadConfig(r.paths.Config)
	if err != nil {
		return ServiceSettings{}, err
	}
	svc := ReadService(cfg)
	svc.ClientKeyEntries = buildClientKeyEntries(r.paths.Root, svc.ClientAPIKeys)
	return svc, nil
}

// SaveService writes the 服务 page and automatically applies listen changes
// when the desktop runtime manages the embedded proxy lifecycle.
func (r *Runtime) SaveService(in ServiceSettings) error {
	if len(in.ClientAPIKeys) == 0 && len(in.ClientKeyEntries) > 0 {
		keys := make([]string, 0, len(in.ClientKeyEntries))
		for _, entry := range in.ClientKeyEntries {
			keys = append(keys, entry.Key)
		}
		in.ClientAPIKeys = keys
	}
	r.editMu.Lock()
	err := r.saveServiceLocked(in)
	r.editMu.Unlock()
	if err != nil {
		return err
	}
	r.emit("server:status", mustStatus(r))
	r.mu.Lock()
	shouldSync := r.autoManage || r.running || r.runError != ""
	r.mu.Unlock()
	if shouldSync {
		go r.applyListenChange()
	}
	return nil
}

func (r *Runtime) saveServiceLocked(in ServiceSettings) error {
	var savedKeys []string
	if err := r.editLocked(func(cfg *config.Config) error {
		if err := ApplyService(cfg, in, r.paths.Auth); err != nil {
			return err
		}
		savedKeys = append([]string(nil), cfg.APIKeys...)
		return nil
	}); err != nil {
		return err
	}
	return syncClientKeyMeta(r.paths.Root, savedKeys, in.ClientKeyEntries, time.Now())
}

func (r *Runtime) edit(apply func(*config.Config) error) error {
	r.editMu.Lock()
	err := r.editLocked(apply)
	r.editMu.Unlock()
	if err == nil {
		r.emit("server:status", mustStatus(r))
	}
	return err
}

func (r *Runtime) editLocked(apply func(*config.Config) error) error {
	cfg, err := loadConfig(r.paths.Config)
	if err != nil {
		return err
	}
	if err := apply(cfg); err != nil {
		return err
	}
	if err := CheckSavedFile(cfg, r.paths.Auth); err != nil {
		return err
	}
	if err := saveConfig(r.paths.Config, cfg); err != nil {
		return err
	}
	if r.effectivePath != "" {
		_, err = r.reloadLocked()
		return err
	}
	return nil
}
