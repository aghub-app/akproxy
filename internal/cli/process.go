package cli

import (
	"os"
	"os/exec"
	"strings"

	"akproxy/internal/desktop"
)

var start = startProcess

func startProcess(launch Launch) error {
	if launch.Dir != "" {
		defer os.RemoveAll(launch.Dir)
	}
	bin, err := findBinary(launch.Argv[0], launch.Clear...)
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

func mergeEnv(base []string, launch Launch) []string {
	drop := map[string]bool{"AKPROXY_WEB_TOKEN": true, "AKPROXY_CONTROL_TOKEN": true, CodexKeyEnv: true}
	for _, key := range launch.Clear {
		drop[strings.ToUpper(key)] = true
	}
	for key := range launch.Env {
		drop[strings.ToUpper(key)] = true
	}
	out := make([]string, 0, len(base)+len(launch.Env))
	for _, item := range base {
		key, _, ok := strings.Cut(item, "=")
		if ok && drop[strings.ToUpper(key)] {
			continue
		}
		out = append(out, item)
	}
	for key, value := range launch.Env {
		out = append(out, key+"="+value)
	}
	return out
}

func findBinary(name string, clear ...string) (string, error) {
	if path, ok := desktop.FindBinaryExcludingEnv(name, clear...); ok {
		return path, nil
	}
	return "", desktop.NewAppError("CLI_AGENT_MISSING", "", "", map[string]string{"agent": name})
}
