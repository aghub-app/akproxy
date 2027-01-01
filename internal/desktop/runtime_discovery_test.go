package desktop

import (
	"os"
	"testing"
)

func TestGenerateControlToken(t *testing.T) {
	a, err := GenerateControlToken()
	if err != nil {
		t.Fatalf("GenerateControlToken() error = %v", err)
	}
	b, err := GenerateControlToken()
	if err != nil {
		t.Fatalf("GenerateControlToken() second error = %v", err)
	}
	if len(a) != 64 || len(b) != 64 {
		t.Fatalf("token lengths = (%d, %d), want (64, 64)", len(a), len(b))
	}
	if a == b {
		t.Fatalf("expected distinct random tokens, got identical %q", a)
	}
	for i := 0; i < len(a); i++ {
		c := a[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			t.Fatalf("token contains non-lowercase-hex char %q in %q", c, a)
		}
	}
}

func TestRuntimeDiscoveryRoundTripAndMineGuard(t *testing.T) {
	root := t.TempDir()
	paths := ResolveDir(root)

	// Missing file returns (zero, false, nil).
	if _, exists, err := ReadRuntimeDiscovery(paths); err != nil || exists {
		t.Fatalf("ReadRuntimeDiscovery(missing) = (exists=%v, err=%v), want (false, nil)", exists, err)
	}

	own, err := NewRuntimeDiscovery("1.2.3", RuntimeModeDesktop, "127.0.0.1:54321", "")
	if err != nil {
		t.Fatalf("NewRuntimeDiscovery() error = %v", err)
	}
	if own.ProtocolVersion != RuntimeProtocolVersion || own.AppName != AppName() || own.PID != os.Getpid() || len(own.ControlToken) != 64 {
		t.Fatalf("unexpected discovery: %+v", own)
	}

	if err := WriteRuntimeDiscovery(paths, own); err != nil {
		t.Fatalf("WriteRuntimeDiscovery() error = %v", err)
	}
	got, exists, err := ReadRuntimeDiscovery(paths)
	if err != nil || !exists {
		t.Fatalf("ReadRuntimeDiscovery() = (exists=%v, err=%v)", exists, err)
	}
	if got != own {
		t.Fatalf("ReadRuntimeDiscovery() = %+v, want %+v", got, own)
	}

	// mine() guard: mismatched PID must NOT remove runtime.json.
	otherPID := own
	otherPID.PID = own.PID + 1
	if err := RemoveRuntimeDiscoveryIfMine(paths, otherPID); err != nil {
		t.Fatalf("RemoveRuntimeDiscoveryIfMine(otherPID) error = %v", err)
	}
	if _, exists, err := ReadRuntimeDiscovery(paths); err != nil || !exists {
		t.Fatalf("runtime.json was removed despite PID mismatch")
	}

	// mine() guard: mismatched StartedAt must NOT remove runtime.json.
	otherStart := own
	otherStart.StartedAt = "2020-01-01T00:00:00Z"
	if err := RemoveRuntimeDiscoveryIfMine(paths, otherStart); err != nil {
		t.Fatalf("RemoveRuntimeDiscoveryIfMine(otherStart) error = %v", err)
	}
	if _, exists, err := ReadRuntimeDiscovery(paths); err != nil || !exists {
		t.Fatalf("runtime.json was removed despite StartedAt mismatch")
	}

	// mine() guard: mismatched Host must NOT remove runtime.json.
	otherHost := own
	otherHost.Host = own.Host + "-other-pod"
	if err := RemoveRuntimeDiscoveryIfMine(paths, otherHost); err != nil {
		t.Fatalf("RemoveRuntimeDiscoveryIfMine(otherHost) error = %v", err)
	}
	if _, exists, err := ReadRuntimeDiscovery(paths); err != nil || !exists {
		t.Fatalf("runtime.json was removed despite Host mismatch")
	}

	// mine() guard: exact {PID, StartedAt, Host} match removes runtime.json.
	if err := RemoveRuntimeDiscoveryIfMine(paths, own); err != nil {
		t.Fatalf("RemoveRuntimeDiscoveryIfMine(own) error = %v", err)
	}
	if _, exists, err := ReadRuntimeDiscovery(paths); err != nil || exists {
		t.Fatalf("runtime.json still exists after matching mine() removal: exists=%v err=%v", exists, err)
	}

	// Second removal on already-deleted file is a safe no-op.
	if err := RemoveRuntimeDiscoveryIfMine(paths, own); err != nil {
		t.Fatalf("RemoveRuntimeDiscoveryIfMine(missing) error = %v", err)
	}
}

func TestReadRuntimeDiscoveryCorruptJSON(t *testing.T) {
	root := t.TempDir()
	paths := ResolveDir(root)
	if err := os.WriteFile(RuntimeDiscoveryPath(paths), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, exists, err := ReadRuntimeDiscovery(paths)
	if !exists || err == nil || ClassifyError(err).Code != ErrCodeConfigRead {
		t.Fatalf("ReadRuntimeDiscovery(corrupt) = (exists=%v, err=%v), want (true, CONFIG_READ_FAILED)", exists, err)
	}
}
