package desktop

import (
	"bytes"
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
