package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestClientKeyNumericReferences(t *testing.T) {
	keys := []ClientKeyEntry{
		{Key: "17", Label: "2"}, // SHA-256 starts with 452354.
		{Key: "second", Label: "452354"},
		{Key: "third", Label: "sha256:452354"},
		{Key: "fourth", Label: "99"},
	}
	for _, allowIndex := range []bool{true, false} {
		for _, ref := range []string{"2", "452354", ""} {
			if ref == "" && allowIndex {
				continue
			}
			if _, err := resolveKey(keys, ref, allowIndex); err == nil || ClassifyError(err).Code != "INVALID_KEY_REF" {
				t.Errorf("accepted %q with allowIndex=%t", ref, allowIndex)
			}
		}
		for ref, want := range map[string]int{"sha256:452354": 0, "99": 3} {
			if got, err := resolveKey(keys, ref, allowIndex); err != nil || got != want {
				t.Errorf("%q with allowIndex=%t: got %d, %v", ref, allowIndex, got, err)
			}
		}
	}
}

func TestClientKeyMetadataLifecycle(t *testing.T) {
	dir := t.TempDir()
	paths := Paths{
		Root:   dir,
		Config: filepath.Join(dir, "config.yaml"),
		Auth:   filepath.Join(dir, "auths"),
	}
	if err := Ensure(paths); err != nil {
		t.Fatal(err)
	}

	rt := &Runtime{paths: paths, emit: func(string, any) {}}
	svc, err := rt.ServiceSettings()
	if err != nil {
		t.Fatal(err)
	}
	if len(svc.ClientKeyEntries) != 1 {
		t.Fatalf("expected 1 initial key entry, got %#v", svc.ClientKeyEntries)
	}
	initial := svc.ClientKeyEntries[0]
	if initial.Key == "" || initial.CreatedAt == "" {
		t.Fatalf("initial key should have key and createdAt: %#v", initial)
	}

	// Ensure raw key is never written in plaintext to client_keys.json.
	metaBytes, err := os.ReadFile(filepath.Join(dir, clientKeysMetaFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(metaBytes), initial.Key) {
		t.Fatalf("client_keys.json must not contain plaintext key")
	}

	// Rename initial key and add a second labeled key.
	svc.ClientKeyEntries = []ClientKeyEntry{
		{Key: initial.Key, Label: "默认本机", CreatedAt: initial.CreatedAt},
		{Key: "sk-second-key-1234", Label: "Cursor"},
	}
	svc.ClientAPIKeys = []string{initial.Key, "sk-second-key-1234"}
	if err := rt.SaveService(svc); err != nil {
		t.Fatal(err)
	}

	reloaded, err := rt.ServiceSettings()
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.ClientKeyEntries) != 2 {
		t.Fatalf("expected 2 entries, got %#v", reloaded.ClientKeyEntries)
	}
	if reloaded.ClientKeyEntries[0].Label != "默认本机" || reloaded.ClientKeyEntries[0].CreatedAt != initial.CreatedAt {
		t.Fatalf("first entry mismatch: %#v", reloaded.ClientKeyEntries[0])
	}
	if reloaded.ClientKeyEntries[1].Label != "Cursor" || reloaded.ClientKeyEntries[1].CreatedAt == "" {
		t.Fatalf("second entry should have label and stamped createdAt: %#v", reloaded.ClientKeyEntries[1])
	}

	// Home() also exposes the same labeled entries.
	home, err := rt.Home()
	if err != nil {
		t.Fatal(err)
	}
	if len(home.ClientKeyEntries) != 2 || home.ClientKeyEntries[1].Label != "Cursor" {
		t.Fatalf("home entries = %#v", home.ClientKeyEntries)
	}

	// Deleting the second key prunes its metadata from client_keys.json.
	reloaded.ClientKeyEntries = reloaded.ClientKeyEntries[:1]
	reloaded.ClientAPIKeys = reloaded.ClientAPIKeys[:1]
	if err := rt.SaveService(reloaded); err != nil {
		t.Fatal(err)
	}
	stored := readClientKeyMeta(dir)
	if len(stored) != 1 {
		t.Fatalf("expected deleted key metadata to be pruned, got %#v", stored)
	}
	if _, ok := stored[clientKeyHash("sk-second-key-1234")]; ok {
		t.Fatalf("deleted key hash still present in client_keys.json")
	}

	// Legacy unlabeled key without client_keys.json leaves CreatedAt empty rather than fabricating one.
	legacyDir := t.TempDir()
	entries := buildClientKeyEntries(legacyDir, []string{"sk-legacy"})
	if len(entries) != 1 || entries[0].Label != "" || entries[0].CreatedAt != "" {
		t.Fatalf("legacy entry should not fabricate timestamp: %#v", entries)
	}
	now := time.Date(2026, 12, 28, 9, 35, 0, 0, time.UTC)
	if err := syncClientKeyMeta(legacyDir, []string{"sk-legacy"}, []ClientKeyEntry{{Key: "sk-legacy", Label: "老密钥"}}, now); err != nil {
		t.Fatal(err)
	}
	afterRename := buildClientKeyEntries(legacyDir, []string{"sk-legacy"})
	if afterRename[0].Label != "老密钥" {
		t.Fatalf("legacy rename = %#v", afterRename)
	}
}
