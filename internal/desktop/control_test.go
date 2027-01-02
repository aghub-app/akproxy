package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

func controlFile(t *testing.T, name string) string {
	t.Helper()
	body, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestControlSettingsRoundTrip(t *testing.T) {
	t.Setenv(EnvPortKey, "")
	r := fixtureRuntime(t)
	initial, err := r.Settings(nil, "", nil)
	if err != nil || len(initial) != 9 {
		t.Fatal(initial, err)
	}
	prefs := DefaultAppPrefs()
	prefs.AutoCheck = false
	if err := WriteAppPrefs(r.paths.Root, prefs); err != nil {
		t.Fatal(err)
	}
	updates := map[string]string{
		"service.listen": "all", "service.port": "18456", "service.debug": "on",
		"service.proxy-url": "http://username:password@localhost:8888", "service.routing-strategy": "fill-first",
		"app.language": "en", "app.usage-percent-mode": "used", "app.usage-reset-mode": "exact", "app.livestream": "on",
	}
	saves := 0
	result, err := r.Settings(updates, "", func(p AppPrefs) error {
		saves++
		return WriteAppPrefs(r.paths.Root, p)
	})
	if err != nil || saves != 1 {
		t.Fatalf("settings save count %d, error %v", saves, err)
	}
	if ReadAppPrefs(r.paths.Root).AutoCheck {
		t.Fatal("unrelated update preferences changed")
	}
	svc, err := r.ServiceSettings()
	if err != nil || svc.ProxyURL != updates["service.proxy-url"] || len(svc.ClientAPIKeys) != 1 {
		t.Fatal("stored proxy credentials or client keys changed", err)
	}
	updates["service.proxy-url"] = "http://localhost:8888"
	got, err := r.Settings(nil, "", nil)
	if err != nil || !maps.Equal(result, updates) || !maps.Equal(got, updates) {
		t.Fatal("returned settings must round-trip with credentials removed", err)
	}
	for k := range updates {
		got, err = r.Settings(nil, k, nil)
		if err != nil || got[k] != initial[k] {
			t.Fatalf("reset %s: %q, %v", k, got[k], err)
		}
	}
	if !maps.Equal(got, initial) {
		t.Fatal("reset did not restore all defaults")
	}
	if err := r.ValidateSettings(); err != nil {
		t.Fatal(err)
	}
}

func TestControlSettingsValidateBeforeWriting(t *testing.T) {
	r := fixtureRuntime(t)
	before := controlFile(t, r.paths.Config)
	for k, v := range map[string]string{
		"app.language": "invalid", "app.livestream": "maybe", "app.usage-percent-mode": "percentage",
		"app.usage-reset-mode": "relative", "service.routing-strategy": "invalid", "service.proxy-url": "ftp://example.test",
		"service.port": "65536", "service.listen": "127.0.0.1:1234", "unknown": "on",
	} {
		values := map[string]string{"service.debug": "on", "app.language": "en"}
		values[k] = v
		if _, err := r.Settings(values, "", func(AppPrefs) error {
			t.Fatalf("invalid %s saved prefs", k)
			return nil
		}); err == nil || controlFile(t, r.paths.Config) != before {
			t.Fatalf("invalid %s accepted or altered YAML", k)
		}
	}
	for _, name := range []string{"app.json", clientKeysMetaFile} {
		t.Run(name, func(t *testing.T) {
			rt := fixtureRuntime(t)
			path := filepath.Join(rt.paths.Root, name)
			if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := rt.ValidateSettings(); err == nil {
				t.Fatal("invalid metadata accepted")
			}
			_, err := rt.Settings(map[string]string{"app.language": "en"}, "", nil)
			_, keyErr := rt.EditClientKey("add", "", "test", "")
			if err == nil || keyErr == nil || controlFile(t, path) != "{" {
				t.Fatal("overwrote invalid metadata")
			}
		})
	}
}

func TestControlStableKeyReferences(t *testing.T) {
	r := fixtureRuntime(t)
	keys, err := r.ClientKeys(false)
	if err != nil || len(keys) != 1 || keys[0].Value != "" {
		t.Fatal("initial key must be masked", err)
	}
	first := keys[0].ID
	if _, err := r.EditClientKey("rm", first, "", ""); err == nil || ClassifyError(err).Code != ErrCodeNoClientKeys {
		t.Fatal("removed the only key", err)
	}
	added, err := r.EditClientKey("add", "", "build", fixtureAPIKey)
	if err != nil || added.Value != fixtureAPIKey || added.ID != clientKeyHash(fixtureAPIKey)[:12] {
		t.Fatal("unexpected key or fingerprint", err)
	}
	if _, err := r.EditClientKey("add", "", "", fixtureAPIKey); err == nil || ClassifyError(err).Code != ErrCodeDuplicateClientKey {
		t.Fatal("duplicate accepted", err)
	}
	for _, ref := range []string{"build", "2", added.ID[:6], "sha256:" + clientKeyHash(fixtureAPIKey)} {
		if value, err := r.SelectClientKey(ref); err != nil || value != fixtureAPIKey {
			t.Fatal("failed to select client key by", ref)
		}
	}
	yaml := controlFile(t, r.paths.Config)
	if _, err := r.EditClientKey("label", first, "build", ""); err != nil || controlFile(t, r.paths.Config) != yaml {
		t.Fatal("label change rewrote YAML", err)
	}
	for _, ref := range []string{"", "1", added.ID[:5], "build", "missing"} {
		if _, err := r.EditClientKey("rm", ref, "", ""); err == nil || ClassifyError(err).Code != "INVALID_KEY_REF" {
			t.Fatalf("unstable or ambiguous reference %q accepted", ref)
		}
	}
	if _, err := r.EditClientKey("rm", first, "", ""); err != nil {
		t.Fatal(err)
	}
	rotated, err := r.EditClientKey("rotate", "build", "", "")
	if err != nil || rotated.Label != "build" || rotated.ID == added.ID || rotated.Value == "" || rotated.Index != 1 {
		t.Fatal("rotation failed after index change", err)
	}
	if _, err := r.SelectClientKey(added.ID); err == nil {
		t.Fatal("stale digest still accepted")
	}
	meta := controlFile(t, filepath.Join(r.paths.Root, clientKeysMetaFile))
	if strings.Contains(meta, rotated.Value) || strings.Contains(meta, added.ID) || strings.Contains(meta, first) || !strings.Contains(meta, rotated.ID) {
		t.Fatal("metadata should contain only the new digest")
	}
}

func TestControlConcurrentKeyAndSettingsEdits(t *testing.T) {
	r := fixtureRuntime(t)
	var wg sync.WaitGroup
	for i := range 5 {
		wg.Go(func() {
			if _, err := r.EditClientKey("add", "", fmt.Sprintf("client-%d", i), ""); err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() {
			if _, err := r.Settings(map[string]string{"service.debug": "on"}, "", nil); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	s, err := r.ServiceSettings()
	if err != nil || len(s.ClientAPIKeys) != 6 || !s.Debug {
		t.Fatal("lost a concurrent mutation", err)
	}
	for i := range 5 {
		if _, err := r.SelectClientKey(fmt.Sprintf("client-%d", i)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestControlReauthorization(t *testing.T) {
	ids := make(chan string, 1)
	defer close(ids)
	r := fixtureRuntime(t, browserFixture(func(ctx context.Context) (*coreauth.Auth, error) {
		select {
		case id := <-ids:
			return fixtureAccount("extra-sdk", id), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}))
	for _, id := range []string{"kimi-1717161234.json", "kimi.ai-1717161234567.json", "kimi-ai-1717161234.json"} {
		if _, err := r.StartLogin("", "", "", id); !errors.Is(err, errWrongAccount) {
			t.Fatal("legacy Kimi reauthorization not rejected", id, err)
		}
	}
	if _, err := r.StartLogin("extra", "kimi", "", ""); err == nil {
		t.Fatal("cross-service login site accepted")
	}
	for _, tc := range []struct{ target, returned, want string }{
		{"", "first.json", "complete"},
		{"first.json", "other.json", "mismatch"},
		{"first.json", "first.json", "complete"},
	} {
		start, err := r.StartLogin("test-web", "", "", tc.target)
		if err != nil || start.Session == "" {
			t.Fatal(err)
		}
		if _, err := r.StartLogin("extra", "", "", ""); err == nil || ClassifyError(err).Code != ErrCodeLoginInProgress {
			t.Fatal("second simultaneous login permitted")
		}
		ids <- tc.returned
		deadline := time.Now().Add(3 * time.Second)
		status := r.RemoteLoginStatus(start.Session)
		for status.Phase == "pending" && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
			status = r.RemoteLoginStatus(start.Session)
		}
		if status.Phase != tc.want {
			t.Fatalf("reauthorize %q with %q: got %s", tc.target, tc.returned, status.Phase)
		}
	}
	records, err := r.ManagedAccounts("test-web")
	if err != nil || len(records) != 1 || records[0].ID != "first.json" {
		t.Fatal("wrong account saved", err)
	}
	if _, err := r.ManageAccount("rm", "first.json"); err != nil {
		t.Fatal(err)
	}
}

func TestControlKeyPlanStaysSeparateFromSources(t *testing.T) {
	catalog := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"key-catalog":{"api":"https://key.example/v1","models":{"key-model":{"limit":{"context":456}}}}}`)
	}))
	defer catalog.Close()
	r := fixtureRuntime(t, fixtureKey{})
	r.catalog.sourceURL, r.catalog.client = catalog.URL, catalog.Client()
	if _, err := r.StartLogin("extra-key", "", "wrong", ""); err == nil {
		t.Fatal("validation skipped")
	}
	login, err := r.StartLogin("test-key", "", fixtureAPIKey, "")
	if err != nil || login.Account == nil || login.Session != "" {
		t.Fatal("key login should finish without a grant", err)
	}
	id := login.Account.ID
	if _, err := r.APISourceDetail(id); err == nil {
		t.Fatal("subscription visible as a custom source")
	}
	items, err := r.ManagedAccounts("extra-key")
	if err != nil || len(items) != 1 || items[0].ID != id {
		t.Fatal("subscription missing", err)
	}
	for _, action := range []string{"show", "refresh"} {
		item, err := r.ManageAccount(action, id)
		b, marshalErr := json.Marshal(item)
		if err != nil || marshalErr != nil || strings.Contains(string(b), fixtureAPIKey) {
			t.Fatal(action, "failed or returned a secret", err, marshalErr)
		}
	}
	entries, err := r.SubscriptionUsage(t.Context(), "test-key")
	if err != nil || len(entries) != 1 || entries[0].Usage.Plan != "key" {
		t.Fatal("host did not query the selected plan", err)
	}
	if _, err := r.ManageAccount("rm", id); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ManageAccount("show", id); err == nil || ClassifyError(err).Code != ErrCodeNotFound {
		t.Fatal("removed subscription still visible")
	}
}
