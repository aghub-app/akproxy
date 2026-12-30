package cli

import (
	"os"
	"os/exec"
	"runtime"
	"strings"

	"akproxy/internal/desktop"
)

var start = startProcess

func startProcess(launch Launch) error {
	if launch.Dir != "" {
		defer os.RemoveAll(launch.Dir)
	}
	bin, err := findBinary(launch.Argv[0])
	if err != nil {
		return err
	}
	cmd := exec.Command(bin, launch.Argv[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = mergeEnv(os.Environ(), launch)
	return cmd.Run()
}

func envKeyNorm(key string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(key)
	}
	return key
}

func mergeEnv(base []string, launch Launch) []string {
	drop := map[string]bool{}
	for _, key := range launch.Clear {
		drop[envKeyNorm(key)] = true
	}
	for key := range launch.Env {
		drop[envKeyNorm(key)] = true
	}
	out := make([]string, 0, len(base)+len(launch.Env))
	for _, item := range base {
		key, _, ok := strings.Cut(item, "=")
		if ok && drop[envKeyNorm(key)] {
			continue
		}
		out = append(out, item)
	}
	for key, value := range launch.Env {
		out = append(out, key+"="+value)
	}
	return out
}

func findBinary(name string) (string, error) {
	if path, ok := desktop.FindBinary(name); ok {
		return path, nil
	}
	return "", newCLIError(ErrCodeCLIAgentNotFound, OutcomeUnchanged, 1, "", map[string]string{"agent": name}, nil)
}
