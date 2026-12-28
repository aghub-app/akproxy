package desktop

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

func loadConfig(path string) (*config.Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("配置无法读取: %w", err)
	}
	cfg, err := config.ParseConfigBytes(data)
	if err != nil {
		return nil, fmt.Errorf("配置无法读取: %w", err)
	}
	return cfg, nil
}

func saveConfig(path string, cfg *config.Config) error {
	if err := config.SaveConfigPreserveComments(path, cfg); err != nil {
		return fmt.Errorf("配置无法保存: %w", err)
	}
	return nil
}

// CreateTemp uses 0600. Keep the temporary file on the destination filesystem.
func writeAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".akproxy-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
