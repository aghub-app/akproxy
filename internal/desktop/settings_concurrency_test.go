package desktop

import (
	"slices"
	"testing"
)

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
