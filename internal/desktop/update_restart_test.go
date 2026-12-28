package desktop

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUpdateRestartOnlySuppressesOneMatchingLaunch(t *testing.T) {
	const target = "1.2.0-rc.2"
	p := Paths{Root: t.TempDir()}
	path := filepath.Join(p.Root, restartFile)
	if p.consumeUpdateRestart(target) {
		t.Fatal("ordinary startup suppressed")
	}
	failure := errors.New("helper unavailable")
	if err := p.RestartForUpdate(target, func() error { return failure }); !errors.Is(err, failure) || p.consumeUpdateRestart(target) {
		t.Fatalf("failed restart left a marker: %v", err)
	}
	for _, v := range []string{"1.1.0", target} {
		if err := p.RestartForUpdate(target, func() error { return nil }); err != nil {
			t.Fatal(err)
		}
		if p.consumeUpdateRestart(v) != (v == target) || p.consumeUpdateRestart(target) {
			t.Fatalf("wrong startup after swap to %s", v)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []updateRestart{{exe, target, time.Now().Add(-time.Second)}, {"other", target, time.Now().Add(time.Minute)}} {
		body, err := json.Marshal(marker)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, body, 0600); err != nil {
			t.Fatal(err)
		}
		if p.consumeUpdateRestart(target) {
			t.Fatal("accepted stale or foreign marker")
		}
	}
	p.Root = filepath.Join(p.Root, "missing")
	if err := p.RestartForUpdate(target, func() error { t.Fatal("restarted without marker"); return nil }); err == nil {
		t.Fatal("expected write error")
	}
}
