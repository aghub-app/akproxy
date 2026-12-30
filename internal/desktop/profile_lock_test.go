package desktop

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const testLockHelperEnv = "AKPROXY_TEST_HOLD_PROFILE_LOCK"

func TestProfileLockSubprocessHelper(t *testing.T) {
	root := os.Getenv(testLockHelperEnv)
	if root == "" {
		return
	}
	lock, err := AcquireProfileLock(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "helper lock failed: %v\n", err)
		os.Exit(2)
	}
	fmt.Println("LOCKED")
	// Wait until parent closes stdin, then release cleanly.
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	_ = lock.Release()
	os.Exit(0)
}

func TestProfileLockBasicAndIdempotentRelease(t *testing.T) {
	root := t.TempDir()

	lock, err := AcquireProfileLock(root)
	if err != nil {
		t.Fatalf("AcquireProfileLock() error = %v", err)
	}
	if lock.Path() != ProfileLockPath(root) {
		t.Fatalf("lock.Path() = %q, want %q", lock.Path(), ProfileLockPath(root))
	}

	// Second non-blocking acquire must fail fast with ErrProfileLocked.
	if second, err := AcquireProfileLock(root); !errors.Is(err, ErrProfileLocked) {
		if second != nil {
			_ = second.Release()
		}
		t.Fatalf("second AcquireProfileLock() = (%v, %v), want ErrProfileLocked", second, err)
	}

	if err := lock.Release(); err != nil {
		t.Fatalf("Release() error = %v", err)
	}
	// Double release and nil release must be safe no-ops.
	if err := lock.Release(); err != nil {
		t.Fatalf("second Release() error = %v", err)
	}
	var nilLock *ProfileLock
	if err := nilLock.Release(); err != nil {
		t.Fatalf("nil Release() error = %v", err)
	}

	// Re-acquire after release must succeed.
	again, err := AcquireProfileLock(root)
	if err != nil {
		t.Fatalf("re-acquire after release error = %v", err)
	}
	_ = again.Release()
}

func TestProfileLockConcurrentGoroutineContention(t *testing.T) {
	root := t.TempDir()
	const workers = 16

	gate := make(chan struct{})
	var (
		wg        sync.WaitGroup
		mu        sync.Mutex
		acquired  []*ProfileLock
		lockedErr int
		otherErr  []error
	)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-gate
			lock, err := AcquireProfileLock(root)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				acquired = append(acquired, lock)
			} else if errors.Is(err, ErrProfileLocked) {
				lockedErr++
			} else {
				otherErr = append(otherErr, err)
			}
		}()
	}
	close(gate)
	wg.Wait()

	for _, l := range acquired {
		_ = l.Release()
	}
	if len(otherErr) > 0 {
		t.Fatalf("unexpected lock errors: %v", otherErr)
	}
	if len(acquired) != 1 || lockedErr != workers-1 {
		t.Fatalf("acquired=%d lockedErr=%d, want acquired=1 lockedErr=%d", len(acquired), lockedErr, workers-1)
	}
}

func TestProfileLockCrossProcessContentionAndContextWait(t *testing.T) {
	root := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() error = %v", err)
	}

	cmd := exec.Command(exe, "-test.run=^TestProfileLockSubprocessHelper$")
	cmd.Env = append(os.Environ(), testLockHelperEnv+"="+root)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start helper: %v", err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	})

	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "LOCKED" {
		t.Fatalf("helper readiness line = %q, err = %v", line, err)
	}

	// Non-blocking acquire must fail immediately with ErrProfileLocked.
	if _, err := AcquireProfileLock(root); !errors.Is(err, ErrProfileLocked) {
		t.Fatalf("AcquireProfileLock while child holds lock: err = %v, want ErrProfileLocked", err)
	}

	// Bounded context timeout must report both ErrProfileLocked and context.DeadlineExceeded.
	timeoutCtx, cancelTimeout := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancelTimeout()
	if _, err := AcquireProfileLockContext(timeoutCtx, root); !errors.Is(err, ErrProfileLocked) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("AcquireProfileLockContext timeout err = %v, want ErrProfileLocked + DeadlineExceeded", err)
	}

	// Explicit cancellation must return context.Canceled promptly.
	cancelCtx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(40 * time.Millisecond)
		cancel()
	}()
	if _, err := AcquireProfileLockContext(cancelCtx, root); !errors.Is(err, context.Canceled) {
		t.Fatalf("AcquireProfileLockContext cancel err = %v, want context.Canceled", err)
	}

	// Release child lock while parent waits via AcquireProfileLockContext.
	waitCtx, cancelWait := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelWait()
	go func() {
		time.Sleep(60 * time.Millisecond)
		_, _ = stdin.Write([]byte("release\n"))
		_ = stdin.Close()
	}()
	lock, err := AcquireProfileLockContext(waitCtx, root)
	if err != nil {
		t.Fatalf("AcquireProfileLockContext after child release error = %v", err)
	}
	_ = lock.Release()
	_ = cmd.Wait()
}

func TestIsProfileInitializedAndInitializeProfile(t *testing.T) {
	t.Run("missing dir is uninitialized with zero writes", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "does-not-exist")
		paths := ResolveDir(root)
		ok, err := IsProfileInitialized(paths)
		if err != nil || ok {
			t.Fatalf("IsProfileInitialized(missing) = (%v, %v), want (false, nil)", ok, err)
		}
		if _, statErr := os.Stat(root); !os.IsNotExist(statErr) {
			t.Fatalf("IsProfileInitialized created directory %s", root)
		}
	})

	t.Run("empty Docker bind-mount dir is uninitialized and initializes cleanly", func(t *testing.T) {
		emptyRoot := t.TempDir()
		paths := ResolveDir(emptyRoot)

		ok, err := IsProfileInitialized(paths)
		if err != nil || ok {
			t.Fatalf("IsProfileInitialized(empty dir) = (%v, %v), want (false, nil)", ok, err)
		}

		created, err := InitializeProfile(paths, "0.0.0.0")
		if err != nil || !created {
			t.Fatalf("InitializeProfile(empty dir) = (%v, %v), want (true, nil)", created, err)
		}

		ok, err = IsProfileInitialized(paths)
		if err != nil || !ok {
			t.Fatalf("IsProfileInitialized(after init) = (%v, %v), want (true, nil)", ok, err)
		}

		proto, err := ReadOwnershipProtocol(paths)
		if err != nil || proto != OwnershipProtocolVersion {
			t.Fatalf("ReadOwnershipProtocol() = (%d, %v), want (%d, nil)", proto, err, OwnershipProtocolVersion)
		}

		cfgBefore, err := os.ReadFile(paths.Config)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(cfgBefore), `host: "0.0.0.0"`) {
			t.Fatalf("expected host 0.0.0.0 in config.yaml, got:\n%s", string(cfgBefore))
		}

		// Second call must be idempotent and preserve existing config.yaml verbatim.
		created2, err := InitializeProfile(paths, "127.0.0.1")
		if err != nil || created2 {
			t.Fatalf("second InitializeProfile() = (%v, %v), want (false, nil)", created2, err)
		}
		cfgAfter, err := os.ReadFile(paths.Config)
		if err != nil {
			t.Fatal(err)
		}
		if string(cfgBefore) != string(cfgAfter) {
			t.Fatalf("idempotent InitializeProfile modified existing config.yaml")
		}
	})

	t.Run("corrupt profile is refused without overwriting", func(t *testing.T) {
		root := t.TempDir()
		paths := ResolveDir(root)
		corrupt := []byte("host: [unclosed yaml\n")
		if err := os.WriteFile(paths.Config, corrupt, 0o600); err != nil {
			t.Fatal(err)
		}

		ok, err := IsProfileInitialized(paths)
		if ok || err == nil {
			t.Fatalf("IsProfileInitialized(corrupt) = (%v, %v), want (false, error)", ok, err)
		}
		if ClassifyError(err).Code != ErrCodeConfigRead {
			t.Fatalf("error code = %q, want %q", ClassifyError(err).Code, ErrCodeConfigRead)
		}

		created, err := InitializeProfile(paths, "127.0.0.1")
		if created || err == nil {
			t.Fatalf("InitializeProfile(corrupt) = (%v, %v), want (false, error)", created, err)
		}
		if ClassifyError(err).Code != ErrCodeConfigRead {
			t.Fatalf("InitializeProfile(corrupt) code = %q, want %q", ClassifyError(err).Code, ErrCodeConfigRead)
		}
		got, err := os.ReadFile(paths.Config)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(corrupt) {
			t.Fatalf("corrupt config.yaml was overwritten")
		}
		if _, statErr := os.Stat(ProfileLockPath(root)); !os.IsNotExist(statErr) {
			t.Fatalf("corrupt profile check should not create .akproxy.lock")
		}
	})

	t.Run("incomplete config without api-keys is refused without overwriting", func(t *testing.T) {
		root := t.TempDir()
		paths := ResolveDir(root)
		incomplete := []byte("host: 127.0.0.1\nport: 8317\n")
		if err := os.WriteFile(paths.Config, incomplete, 0o600); err != nil {
			t.Fatal(err)
		}

		ok, err := IsProfileInitialized(paths)
		if ok || err == nil || ClassifyError(err).Code != ErrCodeConfigRead {
			t.Fatalf("IsProfileInitialized(incomplete) = (%v, %v)", ok, err)
		}
		created, err := InitializeProfile(paths, "")
		if created || err == nil {
			t.Fatalf("InitializeProfile(incomplete) = (%v, %v), want error", created, err)
		}
		got, _ := os.ReadFile(paths.Config)
		if string(got) != string(incomplete) {
			t.Fatalf("incomplete config.yaml was overwritten")
		}
	})

	t.Run("invalid initialHost fails before creating directories", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "should-not-exist")
		paths := ResolveDir(root)
		if created, err := InitializeProfile(paths, "http://127.0.0.1"); created || err == nil {
			t.Fatalf("InitializeProfile(invalid host) = (%v, %v), want error", created, err)
		}
		if _, err := os.Stat(root); !os.IsNotExist(err) {
			t.Fatalf("invalid host should not create directory %s", root)
		}
	})

	t.Run("IPv6 initialHost is bracketed for SDK compatibility", func(t *testing.T) {
		root := t.TempDir()
		paths := ResolveDir(root)
		created, err := InitializeProfile(paths, "::1")
		if err != nil || !created {
			t.Fatalf("InitializeProfile(::1) = (%v, %v)", created, err)
		}
		ok, err := IsProfileInitialized(paths)
		if err != nil || !ok {
			t.Fatalf("IsProfileInitialized after ::1 init = (%v, %v)", ok, err)
		}
	})

	t.Run("IPv6 wildcard :: normalizes to [::] and starts cleanly", func(t *testing.T) {
		root := t.TempDir()
		paths := ResolveDir(root)
		created, err := InitializeProfile(paths, "::")
		if err != nil || !created {
			t.Fatalf("InitializeProfile(::) = (%v, %v)", created, err)
		}
		raw, err := os.ReadFile(paths.Config)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `host: "[::]"`) {
			t.Fatalf("expected bracketed host \"[::]\" in config.yaml, got:\n%s", string(raw))
		}
		ok, err := IsProfileInitialized(paths)
		if err != nil || !ok {
			t.Fatalf("IsProfileInitialized([::]) = (%v, %v)", ok, err)
		}
		if mode, custom := listenModeFromHost("[::]"); mode != listenAll || custom != "" {
			t.Fatalf("listenModeFromHost([::]) = (%q, %q), want (all, \"\")", mode, custom)
		}
		if addr, all := ClientURL(Listen{Host: "[::]", Port: 8317}); addr != "http://127.0.0.1:8317" || !all {
			t.Fatalf("ClientURL([::]) = (%q, %v), want (http://127.0.0.1:8317, true)", addr, all)
		}

		ln, lnErr := net.Listen("tcp", "[::]:0")
		if lnErr != nil {
			t.Skipf("IPv6 wildcard bind unavailable in test environment: %v", lnErr)
		}
		freePort := ln.Addr().(*net.TCPAddr).Port
		_ = ln.Close()

		updated := strings.Replace(string(raw), "port: "+strconv.Itoa(DefaultPort()), "port: "+strconv.Itoa(freePort), 1)
		if err := os.WriteFile(paths.Config, []byte(updated), 0o600); err != nil {
			t.Fatal(err)
		}
		rt, err := NewRuntimeWithOptions(RuntimeOptions{
			Paths:              paths,
			SkipEnsure:         true,
			DisableAgentDetect: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { rt.Shutdown() })
		if err := rt.Start(); err != nil {
			t.Fatalf("Runtime.Start() with host [::] error = %v", err)
		}
		st, err := rt.Status()
		if err != nil || !st.Running || !st.AllInterfaces || st.Address != "http://127.0.0.1:"+strconv.Itoa(freePort) {
			t.Fatalf("Status() with host [::] = (%+v, %v)", st, err)
		}
	})
}

func TestMigrateProfileLock(t *testing.T) {
	t.Run("uninitialized dir fails with ErrProfileNotInitialized and zero writes", func(t *testing.T) {
		root := t.TempDir()
		paths := ResolveDir(root)
		err := MigrateProfileLock(paths)
		if !errors.Is(err, ErrProfileNotInitialized) {
			t.Fatalf("MigrateProfileLock(empty) = %v, want ErrProfileNotInitialized", err)
		}
		entries, _ := os.ReadDir(root)
		if len(entries) != 0 {
			t.Fatalf("MigrateProfileLock(empty) created unexpected files: %v", entries)
		}
	})

	t.Run("migrates valid legacy profile without profile.json", func(t *testing.T) {
		root := t.TempDir()
		paths := ResolveDir(root)
		if err := Ensure(paths); err != nil {
			t.Fatal(err)
		}
		proto, err := ReadOwnershipProtocol(paths)
		if err != nil || proto != 0 {
			t.Fatalf("pre-migration ReadOwnershipProtocol() = (%d, %v), want (0, nil)", proto, err)
		}

		if err := MigrateProfileLock(paths); err != nil {
			t.Fatalf("MigrateProfileLock() error = %v", err)
		}
		proto, err = ReadOwnershipProtocol(paths)
		if err != nil || proto != OwnershipProtocolVersion {
			t.Fatalf("post-migration ReadOwnershipProtocol() = (%d, %v), want (%d, nil)", proto, err, OwnershipProtocolVersion)
		}
	})

	t.Run("fails fast when profile lock is already held", func(t *testing.T) {
		root := t.TempDir()
		paths := ResolveDir(root)
		if err := Ensure(paths); err != nil {
			t.Fatal(err)
		}
		lock, err := AcquireProfileLock(root)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = lock.Release() }()

		if err := MigrateProfileLock(paths); !errors.Is(err, ErrProfileLocked) {
			t.Fatalf("MigrateProfileLock while locked = %v, want ErrProfileLocked", err)
		}
	})

	t.Run("WriteOwnershipProtocol does not downgrade newer version", func(t *testing.T) {
		root := t.TempDir()
		paths := ResolveDir(root)
		if err := os.WriteFile(ProfileMetaPath(root), []byte(`{"ownershipProtocol": 3}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := WriteOwnershipProtocol(paths); err != nil {
			t.Fatalf("WriteOwnershipProtocol() error = %v", err)
		}
		proto, err := ReadOwnershipProtocol(paths)
		if err != nil || proto != 3 {
			t.Fatalf("ReadOwnershipProtocol() = (%d, %v), want (3, nil)", proto, err)
		}
	})
}
