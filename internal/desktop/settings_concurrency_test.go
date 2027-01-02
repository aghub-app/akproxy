package desktop

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"
)

func TestSettingsBaselinesAreInputOnly(t *testing.T) {
	prefs := DefaultAppPrefs()
	if err := json.Unmarshal([]byte(`{"language":"en","base":{"language":"system"}}`), &prefs); err != nil {
		t.Fatal(err)
	}
	if prefs.Base == nil || prefs.Base.Language != "system" || prefs.Language != "en" || !prefs.UsageEnabled {
		t.Fatal("lost the preference baseline, edit or existing defaults")
	}
	var svc ServiceSettings
	if err := json.Unmarshal([]byte(`{"port":9000,"baseKeys":[{"key":"revoked"}]}`), &svc); err != nil {
		t.Fatal(err)
	}
	if svc.Port != 9000 || len(svc.BaseKeys) != 1 || svc.BaseKeys[0].Key != "revoked" {
		t.Fatal("lost the service edit or key baseline")
	}
	for _, value := range []any{prefs, svc} {
		data, err := json.Marshal(value)
		if err != nil || bytes.Contains(data, []byte(`"base`)) || bytes.Contains(data, []byte("revoked")) {
			t.Errorf("%T exposed a write-only snapshot or failed to encode: %v", value, err)
		}
	}
}

func TestServiceDraftConcurrentKeys(t *testing.T) {
	r := fixtureRuntime(t)
	draft, err := r.ServiceSettings()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.EditClientKey("add", "", "cli", fixtureAPIKey); err != nil {
		t.Fatal(err)
	}
	if _, err := r.EditClientKey("label", clientKeyHash(draft.ClientAPIKeys[0]), "renamed", ""); err != nil {
		t.Fatal(err)
	}
	current, err := r.ServiceSettings()
	if err != nil {
		t.Fatal(err)
	}
	draft.Port = 9000
	if err := r.SaveService(draft); err != nil {
		t.Fatal(err)
	}
	got, err := r.ServiceSettings()
	if err != nil || got.Port != 9000 || !slices.Equal(got.ClientKeyEntries, current.ClientKeyEntries) {
		t.Fatal("port save lost a concurrent key or its metadata", err)
	}
	collision := draft
	collision.ClientAPIKeys = []string{fixtureAPIKey}
	collision.ClientKeyEntries = []ClientKeyEntry{{Key: fixtureAPIKey, Label: "ui"}}
	if err := r.SaveService(collision); err == nil || ClassifyError(err).Code != ErrCodeDuplicateClientKey {
		t.Fatal("a concurrent CLI addition must not be mistaken for a retry", err)
	}
	// Replace the original key from the same stale page, keeping the CLI addition.
	draft.ClientAPIKeys = []string{"sk-new-ui-key"}
	draft.ClientKeyEntries = []ClientKeyEntry{{Key: draft.ClientAPIKeys[0], Label: "ui"}}
	if err := r.SaveService(draft); err != nil {
		t.Fatal(err)
	}
	got, err = r.ServiceSettings()
	if err != nil || len(got.ClientKeyEntries) != 2 || got.ClientKeyEntries[0].Label != "ui" || got.ClientKeyEntries[1] != current.ClientKeyEntries[1] {
		t.Fatal("explicit UI replacement must keep the concurrent key", err)
	}
}

func TestServiceDraftRetryAfterReloadFailure(t *testing.T) {
	for _, label := range []string{"ui", ""} {
		r := fixtureRuntime(t)
		draft, err := r.ServiceSettings()
		if err != nil {
			t.Fatal(err)
		}
		draft.ClientAPIKeys = []string{fixtureAPIKey}
		draft.ClientKeyEntries = []ClientKeyEntry{{Key: fixtureAPIKey, Label: label}}
		r.effectivePath = t.TempDir() // A directory cannot be replaced by the projection file.
		if err := r.SaveService(draft); err == nil {
			t.Fatal("expected reload failure")
		}
		got, err := r.ServiceSettings()
		if err != nil || !slices.Equal(got.ClientAPIKeys, draft.ClientAPIKeys) {
			t.Fatal("expected key replacement to have reached config.yaml", err)
		}
		r.effectivePath = ""
		draft.Port = 9000
		if err := r.SaveService(draft); err != nil {
			t.Fatal(err)
		}
		got, err = r.ServiceSettings()
		if err != nil || got.Port != 9000 || !slices.Equal(got.ClientAPIKeys, draft.ClientAPIKeys) ||
			got.ClientKeyEntries[0].Label != label || got.ClientKeyEntries[0].CreatedAt == "" {
			t.Fatal("retry must finish metadata and save the port without duplicating the key", err)
		}
	}
}

func TestControlSettingsListenAliases(t *testing.T) {
	r := fixtureRuntime(t)
	const key = "service.listen"
	for host, want := range map[string]string{
		"127.0.0.1": "local", "localhost": "local", "0.0.0.0": "all", "[::]": "all", "[::1]": "[::1]",
	} {
		set, err := r.Settings(map[string]string{key: host}, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		get, err := r.Settings(nil, "", nil)
		if err != nil || set[key] != want || get[key] != want {
			t.Errorf("%s: set %q, get %q, want %q, error %v", host, set[key], get[key], want, err)
		}
	}
	if _, err := r.Settings(map[string]string{key: "[127.0.0.1]"}, "", nil); err == nil {
		t.Fatal("accepted bracketed IPv4")
	}
}

func TestServiceDraftKeepsRotatedKey(t *testing.T) {
	r := fixtureRuntime(t)
	if _, err := r.EditClientKey("add", "", "second", fixtureAPIKey); err != nil {
		t.Fatal(err)
	}
	draft, err := r.ServiceSettings()
	if err != nil {
		t.Fatal(err)
	}
	rotated, err := r.EditClientKey("rotate", clientKeyHash(draft.ClientAPIKeys[0]), "", "")
	if err != nil {
		t.Fatal(err)
	}
	draft.Debug = true
	if err := r.SaveService(draft); err != nil {
		t.Fatal(err)
	}
	got, err := r.ServiceSettings()
	if err != nil || !got.Debug || !slices.Equal(got.ClientAPIKeys, []string{rotated.Value, fixtureAPIKey}) {
		t.Fatal("stale service draft revived the revoked key", err)
	}
	draft.ClientKeyEntries = slices.Insert(draft.ClientKeyEntries, 1, ClientKeyEntry{Key: "sk-new-ui-key"})
	draft.ClientAPIKeys = entryKeys(draft.ClientKeyEntries)
	if err := r.SaveService(draft); err != nil {
		t.Fatal(err)
	}
	got, err = r.ServiceSettings()
	if err != nil || !slices.Equal(got.ClientAPIKeys, []string{rotated.Value, "sk-new-ui-key", fixtureAPIKey}) {
		t.Fatal("insertion after the revoked key changed the default", err)
	}
}

func TestServiceDraftRotationOrder(t *testing.T) {
	base := []ClientKeyEntry{{Key: "old"}, {Key: "b"}, {Key: "c"}}
	current := []ClientKeyEntry{{Key: "rotated", Label: "cli"}, {Key: "b"}, {Key: "c", Label: "live"}}
	for _, tc := range []struct {
		keys, want []string
	}{
		{[]string{"old", "b", "c"}, []string{"rotated", "b", "c"}},
		{[]string{"old", "b", "new"}, []string{"rotated", "b", "new"}},
		{[]string{"old", "new", "b"}, []string{"rotated", "new", "b"}},
		{[]string{"old", "new"}, []string{"rotated", "new"}},
		{[]string{"old", "c"}, []string{"rotated", "c"}},
		{[]string{"old", "c", "b"}, []string{"rotated", "c", "b"}},
		{[]string{"new", "old", "b"}, []string{"new", "b", "rotated"}},
		{[]string{"c", "b", "old"}, []string{"c", "b", "rotated"}},
	} {
		draft := ServiceSettings{BaseKeys: base, ClientAPIKeys: tc.keys, ClientKeyEntries: slices.Clone(base)}
		draft.ClientKeyEntries[1].Label = "ui"
		if err := draft.mergeKeys(current); err != nil || !slices.Equal(draft.ClientAPIKeys, tc.want) {
			t.Errorf("draft %v: got %v, want %v, error %v", tc.keys, draft.ClientAPIKeys, tc.want, err)
		}
		for _, entry := range draft.ClientKeyEntries {
			if entry.Label != map[string]string{"rotated": "cli", "b": "ui", "c": "live"}[entry.Key] {
				t.Errorf("lost metadata for %s", entry.Key)
			}
		}
	}
}

func TestSettingsConcurrentPrefs(t *testing.T) {
	r := fixtureRuntime(t)
	root := r.paths.Root
	_, err := r.Settings(map[string]string{"app.language": "en"}, "", func(p AppPrefs) error {
		other := ReadAppPrefs(root)
		other.Theme, other.Livestream = "dark", true
		if err := WriteAppPrefs(root, other); err != nil {
			return err
		}
		return WriteAppPrefs(root, p)
	})
	got := ReadAppPrefs(root)
	if err != nil || got.Theme != "dark" || !got.Livestream || got.Language != "en" {
		t.Fatal("settings/apply lost a concurrent preference", err)
	}
}
