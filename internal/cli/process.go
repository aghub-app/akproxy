package cli

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"akproxy/internal/desktop"
)

// start may be set by tests to intercept child process launches.
var start func(Launch) error

// interruptGracePeriod bounds how long startProcessContext waits after sending
// os.Interrupt before forcing termination so temp dirs are always cleaned up.
var interruptGracePeriod = 2 * time.Second

func startWithContext(ctx context.Context, launch Launch) error {
	if start != nil {
		return start(launch)
	}
	return startProcessContext(ctx, launch)
}

func startProcess(launch Launch) error {
	return startProcessContext(context.Background(), launch)
}

func startProcessContext(ctx context.Context, launch Launch) error {
	if launch.Dir != "" {
		defer os.RemoveAll(launch.Dir)
	}
	if ctx != nil && ctx.Err() != nil {
		return interruptedError(ctx.Err())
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
	if ctx != nil && ctx.Err() != nil {
		return interruptedError(ctx.Err())
	}
	if err := cmd.Start(); err != nil {
		return wrapWithOutcome(err, OutcomeUnchanged)
	}
	waitDone := make(chan error, 1)
	go func() {
		waitDone <- cmd.Wait()
	}()
	if ctx == nil {
		return <-waitDone
	}
	select {
	case err := <-waitDone:
		return err
	case <-ctx.Done():
		if cmd.Process != nil {
			_ = cmd.Process.Signal(os.Interrupt)
		}
		timer := time.NewTimer(interruptGracePeriod)
		defer timer.Stop()
		select {
		case err := <-waitDone:
			if err != nil {
				return err
			}
			return interruptedError(ctx.Err())
		case <-timer.C:
			select {
			case err := <-waitDone:
				if err != nil {
					return err
				}
				return interruptedError(ctx.Err())
			default:
			}
			var killErr error
			if cmd.Process != nil {
				killErr = cmd.Process.Kill()
			}
			waitErr := <-waitDone
			if killErr != nil && waitErr != nil {
				return waitErr
			}
			return interruptedError(ctx.Err())
		}
	}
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
