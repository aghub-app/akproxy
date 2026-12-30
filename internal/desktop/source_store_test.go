package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

func TestSourceMigration(t *testing.T) {
	var rev atomic.Int32
	upstream := sourceUpstream(t, &rev)
	r := newTestRuntimeWithCatalog(t, upstream)
	r.catalog.sourceURL = upstream.URL + "/catalog"
	address := sourceTestAddress(t)
	base := strings.Replace(defaultConfig(r.paths.Auth, "client"), `proxy-url: ""`, "proxy-url: "+upstream.URL, 1)
	base += fmt.Sprintf(`
# hand-written and managed entries side by side
openai-compatibility:
  - name: handwritten
    base-url: %[1]s/v1
    api-key-entries: [{api-key: fixture}]
    models: [{name: test-manual, alias: test-manual}]
  - name: akproxy-opencode-go-old
    base-url: %[1]s/openai/v1
    api-key-entries: [{api-key: fixture}]
    models: [{name: test-o0, alias: test-o0, display-name: Test, max-context-length: 8000, input-modalities: [text, image]}]
claude-api-key:
  - api-key: fixture
    base-url: %[1]s/claude
    models: [{name: test-c0, alias: test-c0, is-compat: true}]
gemini-api-key:
  - api-key: fixture
    base-url: %[1]s/google
    models: [{name: test-g0, alias: test-g0, is-compat: true}]
`, upstream.URL)
	sourceWrite(t, r.paths.Config, base)
	// PR 2 wrote no version field.
	sourceWrite(t, r.sourcesPath(), fmt.Sprintf(`{"sources":[{"id":"old","page":"opencode-go","apiKey":"fixture","models":["test-c0","test-g0","test-o0"],"bindings":{"openaiNames":["akproxy-opencode-go-old"],"claudeUrls":["%[1]s/claude"],"geminiUrls":["%[1]s/google"]}}]}`, upstream.URL))
	if err := r.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Shutdown)
	data := sourceBytes(t, r.sourcesPath())
	var f apiSourcesFile
	if err := json.Unmarshal(data, &f); err != nil || f.Version != 2 || len(f.Sources) != 1 || len(f.Sources[0].Endpoints) != 3 || bytes.Contains(data, []byte("bindings")) {
		t.Fatalf("v2 migration failed: %v", err)
	}
	if info, err := os.Stat(r.sourcesPath()); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0600) {
		t.Fatal("sources must be private")
	}
	for _, key := range []string{"displayName", "inputModalities", "isCompat", "maxContextLength", "baseUrl", "alias"} {
		if !bytes.Contains(data, []byte(`"`+key+`"`)) {
			t.Fatalf("missing v2 metadata %s", key)
		}
	}
	if _, err := r.APISources("all"); err != nil || !bytes.Equal(data, sourceBytes(t, r.sourcesPath())) {
		t.Fatal("v2 reload must be idempotent")
	}
	cfg, err := loadConfig(r.effectivePath)
	if err != nil || len(cfg.OpenAICompatibility) != 2 || len(cfg.ClaudeKey) != 1 || len(cfg.GeminiKey) != 1 {
		t.Fatalf("duplicate or missing credentials: %v", err)
	}
	managed := []string{"test-o0", "test-c0", "test-g0"}
	awaitSourceModels(t, address, "client", managed, nil)
	checkSourceChat(t, address, "client", "test-manual", "test-o0", "test-c0", "test-g0")
	rev.Store(1)
	if _, err := r.RefreshAPISource("old"); err != nil {
		t.Fatal(err)
	}
	replacements := []string{"test-o1", "test-c1", "test-g1"}
	awaitSourceModels(t, address, "client", replacements, managed)
	managed = append(managed, replacements...)
	if err := r.DeleteAPISource("old"); err != nil {
		t.Fatal(err)
	}
	awaitSourceModels(t, address, "client", []string{"test-manual"}, managed)
	checkSourceChat(t, address, "client", "test-manual")
	if string(sourceBytes(t, r.paths.Config)) != base {
		t.Fatal("migration or deletion rewrote user YAML")
	}
	svc, err := r.ServiceSettings()
	if err != nil {
		t.Fatal(err)
	}
	svc.RoutingStrategy = strategyFillFirst
	if err := r.SaveService(svc); err != nil {
		t.Fatal(err)
	}
	if err := r.Restart(); err != nil {
		t.Fatal(err)
	}
	awaitSourceModels(t, address, "client", []string{"test-manual"}, managed)
	// A user edit invalidates the fingerprint; do not claim the edited node.
	sourceWrite(t, r.paths.Config, strings.ReplaceAll(base, "test-o0", "user-edited"))
	awaitSourceModels(t, address, "client", []string{"user-edited"}, managed)
}

func TestSourceMigrationDoesNotGuess(t *testing.T) {
	r := newTestRuntimeWithCatalog(t, nil)
	base := defaultConfig(r.paths.Auth, "client") + `
openai-compatibility:
  - {name: collision, base-url: 'https://one.test', api-key-entries: [{api-key: user}], models: [{name: a}]}
  - {name: ambiguous, base-url: 'https://two.test', api-key-entries: [{api-key: fixture}], models: [{name: b}]}
  - {name: ambiguous, base-url: 'https://three.test', api-key-entries: [{api-key: fixture}], models: [{name: c}]}
claude-api-key:
  - {api-key: fixture, base-url: 'https://a.test', headers: {X-User: custom}, models: [{name: a}]}
gemini-api-key:
  - {api-key: other, base-url: 'https://g.test', models: [{name: b}]}
`
	sourceWrite(t, r.paths.Config, base)
	sourceWrite(t, r.sourcesPath(), `{"version":1,"sources":[{"id":"legacy","page":"custom","apiKey":"fixture","bindings":{"openaiNames":["collision","ambiguous","missing"],"claudeUrls":["https://a.test"],"geminiUrls":["https://g.test"]}}]}`)
	file, err := r.loadSourcesLocked()
	if err != nil || file.Version != 2 || len(file.Sources[0].Endpoints) != 0 || len(file.Legacy) != 0 {
		t.Fatalf("claimed unconfirmed binding: %v", err)
	}
	if err := r.DeleteAPISource("legacy"); err != nil {
		t.Fatal(err)
	}
	_, cfg, err := r.projectLocked()
	if err != nil || len(cfg.OpenAICompatibility) != 3 || len(cfg.ClaudeKey) != 1 || len(cfg.GeminiKey) != 1 || string(sourceBytes(t, r.paths.Config)) != base {
		t.Fatalf("lost hand-written entry: %v", err)
	}
}

func TestSourceRejectsCorruptFile(t *testing.T) {
	r := newTestRuntimeWithCatalog(t, nil)
	for _, bad := range []string{`{"sources":[`, `{}`, `null`, `{"version":3,"sources":[]}`, `{"version":2,"sources":[{"id":"old","apiKey":"fixture"}]}`, `{"version":2,"sources":[{"id":"old","apiKey":"fixture","endpoints":[{}]}]}`} {
		sourceWrite(t, r.sourcesPath(), bad)
		if _, err := r.APISources("all"); err == nil {
			t.Fatal("corrupt sources reported as empty")
		}
		if err := r.DeleteAPISource("old"); err == nil || string(sourceBytes(t, r.sourcesPath())) != bad {
			t.Fatal("overwrote corrupt sources")
		}
		if err := r.Start(); err == nil || r.effectivePath != "" {
			t.Fatal("started or leaked config with invalid sources")
		}
	}
}

func TestSourceConcurrentMutations(t *testing.T) {
	r := newTestRuntimeWithCatalog(t, nil)
	var block atomic.Bool
	entered, release := make(chan struct{}, 1), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if block.Load() {
			select {
			case entered <- struct{}{}:
			default:
			}
			<-release
		}
		fmt.Fprint(w, `{"data":[{"id":"local"}]}`)
	}))
	defer srv.Close()
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	var wg sync.WaitGroup
	for i := range 5 {
		wg.Go(func() {
			if _, err := r.AddCustomSource(fmt.Sprintf("fixture-%d", i), srv.URL); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	records, err := r.sourceRecords()
	if err != nil || len(records) != 5 {
		t.Fatalf("concurrent add lost records: %v", err)
	}
	block.Store(true)
	result := make(chan error, 1)
	go func() { _, err := r.RefreshAPISource(records[0].ID); result <- err }()
	awaitResult(t, entered)
	err = r.DeleteAPISource(records[0].ID)
	unblock()
	if err != nil || awaitResult(t, result) == nil {
		t.Fatal("refresh resurrected deleted record")
	}
	rows, err := r.sourceRecords()
	if err != nil || len(rows) != 4 || findSourceIndex(rows, records[0].ID) >= 0 {
		t.Fatal("concurrent deletion lost")
	}
}

func TestProjectEffectiveConfigV8(t *testing.T) {
	base := []byte(`config-version: 8
server: {port: 8317, host: 127.0.0.1}
access: {api-keys: [client, 00123]}
oauth: {auth-dir: /wrong}
api-keys:
  claude:
    - base-url: https://manual.example
      keys: [{api-key: original, models: [{name: original}]}]
custom: {untouched: value}
`)
	endpoints := planEndpoints("test", CatalogProvider{API: "https://managed.example/v1", NPM: "anthropic", Models: []CatalogModel{{ID: "managed"}}})
	sources := apiSourcesFile{Version: 2, Sources: []apiSourceRecord{{APIKey: "managed", Endpoints: endpoints}}}
	data, err := projectEffectiveConfig(base, sources, "/app/auths", 8999)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.ParseConfigBytes(data)
	if err != nil || cfg.AuthDir != "/app/auths" || cfg.Port != 8999 || len(cfg.ClaudeKey) != 2 || cfg.ClaudeKey[0].APIKey != "original" || !slices.Equal(cfg.APIKeys, []string{"client", "00123"}) || !bytes.Contains(data, []byte("untouched: value")) {
		t.Fatalf("v8 projection lost user fields: %v", err)
	}
}

func TestSourceReadOnlyLegacyV1DoesNotWrite(t *testing.T) {
	r := newTestRuntimeWithCatalog(t, nil)
	usageSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		fmt.Fprint(w, `{"plan":"Go","weekly":{"percent":25}}`)
	}))
	defer usageSrv.Close()
	origUsageURL := openCodeGoUsageURL
	openCodeGoUsageURL = usageSrv.URL
	t.Cleanup(func() { openCodeGoUsageURL = origUsageURL })

	base := defaultConfig(r.paths.Auth, "client") + `
openai-compatibility:
  - name: akproxy-opencode-go-plan
    base-url: https://opencode.example/openai/v1
    api-key-entries: [{api-key: plan-fixture}]
    models: [{name: plan-o1, alias: plan-o1}]
  - name: akproxy-custom-legacy
    base-url: https://custom.example/v1
    api-key-entries: [{api-key: custom-fixture}]
    models: [{name: custom-m1, alias: custom-m1}, {name: custom-m2, alias: custom-m2}]
claude-api-key:
  - api-key: plan-fixture
    base-url: https://opencode.example/claude
    models: [{name: plan-c1, alias: plan-c1, is-compat: true}]
`
	sourceWrite(t, r.paths.Config, base)
	legacyV1 := `{"version":1,"sources":[` +
		`{"id":"legacy-plan","page":"opencode-go","apiKey":"plan-fixture","label":"plan-fixture","bindings":{"openaiNames":["akproxy-opencode-go-plan"],"claudeUrls":["https://opencode.example/claude"]}},` +
		`{"id":"legacy-custom","page":"custom","apiKey":"custom-fixture","label":"custom.example","baseUrl":"https://custom.example/v1","protocol":"openai","bindings":{"openaiNames":["akproxy-custom-legacy"]}}` +
		`]}`
	sourceWrite(t, r.sourcesPath(), legacyV1)

	past := time.Now().Add(-1 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(r.sourcesPath(), past, past); err != nil {
		t.Fatal(err)
	}
	beforeInfo, err := os.Stat(r.sourcesPath())
	if err != nil {
		t.Fatal(err)
	}
	beforeEntries, err := os.ReadDir(r.paths.Root)
	if err != nil {
		t.Fatal(err)
	}

	// Lock down permissions so any attempted write would also fail at the OS layer.
	if err := os.Chmod(r.sourcesPath(), 0o444); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(r.paths.Root, 0o555); err != nil {
			t.Fatal(err)
		}
	}
	restoreWritable := func() {
		if runtime.GOOS != "windows" {
			_ = os.Chmod(r.paths.Root, 0o700)
		}
		_ = os.Chmod(r.sourcesPath(), 0o600)
	}
	t.Cleanup(restoreWritable)

	// 1. APISources("all") and APISources("custom") return complete v2 views.
	allSources, err := r.APISources("all")
	if err != nil || len(allSources) != 2 {
		t.Fatalf("APISources(all) = %+v, err=%v", allSources, err)
	}
	customSources, err := r.APISources("custom")
	if err != nil || len(customSources) != 1 || customSources[0].ID != "legacy-custom" || customSources[0].ModelCount != 2 {
		t.Fatalf("APISources(custom) = %+v, err=%v", customSources, err)
	}

	// 2. APISourceDetail returns v2 models decoded from v1 bindings.
	customDetail, err := r.APISourceDetail("legacy-custom")
	if err != nil || !slices.Equal(customDetail.Models, []string{"custom-m1", "custom-m2"}) {
		t.Fatalf("APISourceDetail = %+v, err=%v", customDetail, err)
	}

	// 3. SubscriptionAccountDetail returns v2 models decoded from v1 bindings.
	planDetail, err := r.SubscriptionAccountDetail("opencode-go", "legacy-plan")
	if err != nil || len(planDetail.ModelDetails) != 2 {
		t.Fatalf("SubscriptionAccountDetail = %+v, err=%v", planDetail, err)
	}

	// 4. Home reads v1 sources without writing.
	home, err := r.Home()
	if err != nil || !home.HasCredentials {
		t.Fatalf("Home() = %+v, err=%v", home, err)
	}

	// 5. Usage read paths (FetchAllSubscriptionUsage, AllSubscriptionUsage, AccountUsage) do not write.
	usageEntries, err := FetchAllSubscriptionUsage(context.Background(), r.paths, "opencode-go")
	if err != nil || len(usageEntries) != 1 || len(usageEntries[0].Usage.Windows) != 1 || usageEntries[0].Usage.Windows[0].Used != 25 {
		t.Fatalf("FetchAllSubscriptionUsage = %+v, err=%v", usageEntries, err)
	}
	allUsage, err := r.AllSubscriptionUsage(context.Background())
	if err != nil || len(allUsage) != 1 {
		t.Fatalf("AllSubscriptionUsage = %+v, err=%v", allUsage, err)
	}
	acctUsage, err := r.AccountUsage("opencode-go")
	if err != nil || len(acctUsage) != 1 || acctUsage[0].ID != "legacy-plan" {
		t.Fatalf("AccountUsage = %+v, err=%v", acctUsage, err)
	}

	// 6. Failed mutation lookup does not mutate legacy v1 file either.
	if err := r.DeleteAPISource("does-not-exist"); err == nil {
		t.Fatal("expected NOT_FOUND error for nonexistent source")
	}

	// Verify ZERO writes occurred: identical bytes, identical mtime, no extra files.
	if got := string(sourceBytes(t, r.sourcesPath())); got != legacyV1 {
		t.Fatalf("read-only operations mutated sources.json:\ngot:  %s\nwant: %s", got, legacyV1)
	}
	afterInfo, err := os.Stat(r.sourcesPath())
	if err != nil {
		t.Fatal(err)
	}
	if !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
		t.Fatalf("sources.json mtime changed on read: before=%v after=%v", beforeInfo.ModTime(), afterInfo.ModTime())
	}
	afterEntries, err := os.ReadDir(r.paths.Root)
	if err != nil {
		t.Fatal(err)
	}
	if len(afterEntries) != len(beforeEntries) {
		t.Fatalf("directory entry count changed on read: before=%d after=%d", len(beforeEntries), len(afterEntries))
	}

	// 7. A real mutating write path persists the v2 upgrade cleanly.
	restoreWritable()
	if err := r.DeleteAPISource("legacy-custom"); err != nil {
		t.Fatalf("DeleteAPISource failed: %v", err)
	}
	persisted := sourceBytes(t, r.sourcesPath())
	var upgraded apiSourcesFile
	if err := json.Unmarshal(persisted, &upgraded); err != nil || upgraded.Version != 2 || len(upgraded.Sources) != 1 ||
		upgraded.Sources[0].ID != "legacy-plan" || len(upgraded.Sources[0].Endpoints) != 2 || bytes.Contains(persisted, []byte("bindings")) {
		t.Fatalf("mutating write did not persist v2 upgrade: %s (err=%v)", persisted, err)
	}
}

func TestSourceStoppedV1ReadThenUserEditThenDeletePreservesEditedYAML(t *testing.T) {
	r := newTestRuntimeWithCatalog(t, nil)
	base := defaultConfig(r.paths.Auth, "client") + `
openai-compatibility:
  - name: akproxy-custom-legacy
    base-url: https://custom.example/v1
    api-key-entries: [{api-key: custom-fixture}]
    models: [{name: custom-m1, alias: custom-m1}]
`
	sourceWrite(t, r.paths.Config, base)
	legacyV1 := `{"version":1,"sources":[{"id":"legacy-custom","page":"custom","apiKey":"custom-fixture","label":"custom.example","baseUrl":"https://custom.example/v1","protocol":"openai","bindings":{"openaiNames":["akproxy-custom-legacy"]}}]}`
	sourceWrite(t, r.sourcesPath(), legacyV1)

	// 1. Stopped runtime reads legacy v1 without writing to disk, caching the confirmed v2 view.
	gotSources, err := r.APISources("all")
	if err != nil || len(gotSources) != 1 || gotSources[0].ModelCount != 1 {
		t.Fatalf("APISources(all) = %+v, err=%v", gotSources, err)
	}
	if string(sourceBytes(t, r.sourcesPath())) != legacyV1 {
		t.Fatal("read-only APISources mutated v1 sources.json")
	}

	// Verify caller mutation of a decoded snapshot cannot corrupt the cache.
	r.editMu.Lock()
	firstDecode, err := r.readSourcesLocked()
	r.editMu.Unlock()
	if err != nil || len(firstDecode.Sources) != 1 || len(firstDecode.Legacy) != 1 {
		t.Fatalf("readSourcesLocked = %+v, err=%v", firstDecode, err)
	}
	firstDecode.Sources[0].ID = "corrupted-in-caller"
	firstDecode.Legacy[0] = "corrupted-fingerprint"

	// 2. User edits config.yaml before any write-path migration occurs.
	editedBase := strings.ReplaceAll(base, "custom-m1", "user-edited")
	sourceWrite(t, r.paths.Config, editedBase)

	// 3. DeleteAPISource reuses the cached pre-edit Legacy fingerprint, so the
	// user's edited YAML node is NOT fingerprinted or shadowed.
	if err := r.DeleteAPISource("legacy-custom"); err != nil {
		t.Fatalf("DeleteAPISource failed: %v", err)
	}
	if r.legacySources != nil {
		t.Fatal("legacySources cache should be cleared after saving v2")
	}
	_, cfg, err := r.projectLocked()
	if err != nil {
		t.Fatalf("projectLocked failed: %v", err)
	}
	if len(cfg.OpenAICompatibility) != 1 || len(cfg.OpenAICompatibility[0].Models) != 1 || cfg.OpenAICompatibility[0].Models[0].Name != "user-edited" {
		t.Fatalf("user-edited YAML node was shadowed or lost: %+v", cfg.OpenAICompatibility)
	}

	// 4. Changing v1 bytes on disk invalidates any cached snapshot.
	otherV1 := `{"version":1,"sources":[{"id":"legacy-other","page":"custom","apiKey":"custom-fixture","label":"custom.example","baseUrl":"https://custom.example/v1","protocol":"openai","bindings":{"openaiNames":["akproxy-custom-legacy"]}}]}`
	sourceWrite(t, r.sourcesPath(), legacyV1)
	if _, err := r.APISources("all"); err != nil {
		t.Fatal(err)
	}
	sourceWrite(t, r.sourcesPath(), otherV1)
	afterSwap, err := r.APISources("all")
	if err != nil || len(afterSwap) != 1 || afterSwap[0].ID != "legacy-other" {
		t.Fatalf("cache did not invalidate when sources.json bytes changed: %+v (err=%v)", afterSwap, err)
	}
	if err := os.Remove(r.sourcesPath()); err != nil {
		t.Fatal(err)
	}
	afterRemove, err := r.APISources("all")
	if err != nil || len(afterRemove) != 0 || r.legacySources != nil {
		t.Fatalf("cache did not clear when sources.json disappeared: %+v (err=%v)", afterRemove, err)
	}
}

func TestSourceFailedStartAndCorruptConfigAfterCachedV1Read(t *testing.T) {
	r := newTestRuntimeWithCatalog(t, nil)
	base := defaultConfig(r.paths.Auth, "client") + `
redis-usage-queue-retention-seconds: 3601
openai-compatibility:
  - name: akproxy-custom-legacy
    base-url: https://custom.example/v1
    api-key-entries: [{api-key: custom-fixture}]
    models: [{name: custom-m1, alias: custom-m1}]
`
	sourceWrite(t, r.paths.Config, base)
	legacyV1 := `{"version":1,"sources":[{"id":"legacy-custom","page":"custom","apiKey":"custom-fixture","label":"custom.example","baseUrl":"https://custom.example/v1","protocol":"openai","bindings":{"openaiNames":["akproxy-custom-legacy"]}}]}`
	sourceWrite(t, r.sourcesPath(), legacyV1)

	// 1. Quiet YAML validation succeeds on legacy v1 read (incl. retention warning field).
	if got, err := r.APISources("all"); err != nil || len(got) != 1 || got[0].ModelCount != 1 {
		t.Fatalf("APISources(all) = %+v, err=%v", got, err)
	}
	if string(sourceBytes(t, r.sourcesPath())) != legacyV1 {
		t.Fatal("read mutated v1 sources.json")
	}

	// 2. Corrupt config.yaml: cached v1 read MUST fail cleanly AND Start() MUST fail without mutating sources.json.
	sourceWrite(t, r.paths.Config, "host: [\ninvalid")
	if _, err := r.APISources("all"); err == nil {
		t.Fatal("cached v1 read ignored corrupted config.yaml")
	}
	if err := r.Start(); err == nil {
		t.Cleanup(r.Shutdown)
		t.Fatal("Start() succeeded with corrupted config.yaml")
	}
	if string(sourceBytes(t, r.sourcesPath())) != legacyV1 {
		t.Fatalf("failed Start() on corrupt YAML mutated v1 sources.json: %s", sourceBytes(t, r.sourcesPath()))
	}

	// 3. Valid YAML that fails CheckRunnable (no client api-keys): Start() MUST fail without mutating sources.json.
	unrunnable := strings.Replace(base, "api-keys:\n  - \"client\"", "api-keys: []", 1)
	sourceWrite(t, r.paths.Config, unrunnable)
	if err := r.Start(); err == nil {
		t.Cleanup(r.Shutdown)
		t.Fatal("Start() succeeded without client api-keys")
	}
	if string(sourceBytes(t, r.sourcesPath())) != legacyV1 {
		t.Fatalf("failed Start() on unrunnable config mutated v1 sources.json: %s", sourceBytes(t, r.sourcesPath()))
	}

	// 4. decodeConfigYAMLQuiet matches SDK multi-doc stream rules and semantic validation.
	if err := decodeConfigYAMLQuiet([]byte("host: 127.0.0.1\nport: 8317\n---\nnotes: trailing-doc\n")); err != nil {
		t.Fatalf("decodeConfigYAMLQuiet rejected valid multi-doc YAML: %v", err)
	}
	for name, bad := range map[string]string{
		"empty":            "",
		"list":             "- a\n- b\n",
		"bad_trailing_doc": "host: 127.0.0.1\n---\n: bad\n",
		"unsupported_v":    "config-version: 99\nserver: {port: 8317}\n",
		"bad_trusted":      "host: 127.0.0.1\ntrusted-proxies:\n  - \"not-a-cidr\"\n",
		"overlong_secret":  "host: 127.0.0.1\nremote-management:\n  secret-key: \"" + strings.Repeat("x", 73) + "\"\n",
	} {
		if err := decodeConfigYAMLQuiet([]byte(bad)); err == nil {
			t.Errorf("decodeConfigYAMLQuiet(%s) succeeded, want error", name)
		}
	}
}
