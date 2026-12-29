package desktop

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

type fixtureWeb struct {
	fixtureBrowser
	sync providerModelSyncSpec
}

func webFixture() fixtureWeb {
	return fixtureWeb{
		fixtureBrowser: browserFixture(func(context.Context) (*coreauth.Auth, error) {
			return fixtureAccount("extra-sdk", "web.json"), nil
		}),
		sync: providerModelSyncSpec{
			provider: "extra-sdk", catalogProvider: "extra-catalog",
			isEligible:  func(model CatalogModel) bool { return model.ID == "addon" },
			toModelInfo: func(model CatalogModel) *cliproxy.ModelInfo { return &cliproxy.ModelInfo{ID: model.ID} },
		},
	}
}

func (web fixtureWeb) SyncSpec() providerModelSyncSpec { return web.sync }
func (fixtureWeb) AccountUsage(ctx context.Context, record *coreauth.Auth) (AccountUsage, error) {
	if record.ID == "bad.json" {
		return AccountUsage{}, errors.New("quota unavailable")
	}
	return AccountUsage{Plan: record.Provider}, ctx.Err()
}

type fixtureDevice struct {
	login func(context.Context) (*coreauth.Auth, error)
}

func (fixtureDevice) Spec() Spec {
	return Spec{ID: "extra-device", Name: "Device", Aliases: []string{"test-device"}}
}
func (fixtureDevice) DeviceEvent() string { return "login:extra-code" }
func (device fixtureDevice) DeviceAuth(emit Emit, _ *http.Client) auth.Authenticator {
	return fixtureLogin{"device-sdk", func(ctx context.Context) (*coreauth.Auth, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) < 14*time.Minute || time.Until(deadline) > 15*time.Minute {
			return nil, errors.New("wrong device deadline")
		}
		emit(device.DeviceEvent(), "code")
		return device.login(ctx)
	}}
}
func (fixtureDevice) AccountUsage(context.Context, *coreauth.Auth) (AccountUsage, error) {
	return AccountUsage{Plan: "device"}, nil
}

type fixtureKey struct{}

const fixtureAPIKey = "test-only-key-123456789"

func (fixtureKey) Spec() Spec {
	return Spec{ID: "extra-key", Name: "Key", Aliases: []string{"test-key"}}
}
func (fixtureKey) CatalogID() string { return "key-catalog" }
func (fixtureKey) ValidateKey(_ context.Context, _ *http.Client, key string, catalog CatalogProvider) error {
	if key != fixtureAPIKey || catalog.ID != "key-catalog" {
		return errors.New("invalid fixture key or catalog")
	}
	return nil
}
func (fixtureKey) KeyUsage(_ context.Context, key string) (AccountUsage, error) {
	if key != fixtureAPIKey {
		return AccountUsage{}, errors.New("wrong stored key")
	}
	return AccountUsage{Plan: "key"}, nil
}

type noOnboarding struct{ Adapter }
type mixedOnboarding struct {
	fixtureBrowser
	Device
}
type mixedMeter struct {
	fixtureBrowser
	KeyMeter
}
type mixedKeyMeter struct {
	fixtureKey
	AccountMeter
}
type missingCatalog struct{ fixtureKey }

func (missingCatalog) CatalogID() string { return "" }

func TestRegistryRejectsInvalidAdapters(t *testing.T) {
	web := webFixture()
	browser := web.fixtureBrowser
	invalid := func(change func(*fixtureWeb)) fixtureWeb {
		adapter := webFixture()
		change(&adapter)
		return adapter
	}
	for name, adapters := range map[string][]Adapter{
		"nil":                         {nil},
		"no onboarding":               {noOnboarding{web}},
		"two onboarding methods":      {mixedOnboarding{browser, fixtureDevice{}}},
		"key meter on browser":        {mixedMeter{browser, fixtureKey{}}},
		"account meter on key":        {mixedKeyMeter{fixtureKey{}, web}},
		"duplicate ID":                {web, web},
		"reserved ID":                 {invalid(func(web *fixtureWeb) { web.spec.ID = "custom" })},
		"alias shadows later service": {invalid(func(web *fixtureWeb) { web.spec.Aliases = []string{" EXTRA-KEY "} }), fixtureKey{}},
		"legacy shadows alias":        {fixtureKey{}, invalid(func(web *fixtureWeb) { web.routes[0].LegacyProviders = []string{"test-key"} })},
		"no routes":                   {fixtureBrowser{spec: browser.spec}},
		"duplicate route":             {invalid(func(web *fixtureWeb) { web.routes = append(web.routes, web.routes[0]) })},
		"empty login ID":              {invalid(func(web *fixtureWeb) { web.routes[0].LoginID = "" })},
		"provider mismatch":           {invalid(func(web *fixtureWeb) { web.routes[0].Provider = "different" })},
		"missing authenticator":       {invalid(func(web *fixtureWeb) { web.routes[0].Authenticator = nil })},
		"missing callback path":       {invalid(func(web *fixtureWeb) { web.routes[0].CallbackPort = 1234 })},
		"missing catalog":             {missingCatalog{}},
		"empty exclusion":             {invalid(func(web *fixtureWeb) { web.spec.ExcludeTemplates = []string{""} })},
		"foreign catalog mapping":     {invalid(func(web *fixtureWeb) { web.spec.CatalogByProvider["other"] = "catalog" })},
		"foreign sync provider":       {invalid(func(web *fixtureWeb) { web.sync.provider = "other" })},
		"sync catalog mismatch":       {invalid(func(web *fixtureWeb) { web.sync.catalogProvider = "other" })},
		"missing eligibility":         {invalid(func(web *fixtureWeb) { web.sync.isEligible = nil })},
		"missing mapper":              {invalid(func(web *fixtureWeb) { web.sync.toModelInfo = nil })},
	} {
		t.Run(name, func(t *testing.T) {
			if registry, err := NewRegistry(adapters...); err == nil || registry != nil {
				t.Fatalf("accepted %s", name)
			}
		})
	}
}

func TestRegistrySnapshotsRoutesAndSkipsUnmeteredServices(t *testing.T) {
	browser := webFixture().fixtureBrowser
	runtime := fixtureRuntime(t, browser)
	browser.spec.Aliases[0] = "changed"
	browser.spec.ExcludeTemplates[0] = "changed"
	browser.spec.CatalogByProvider["extra-sdk"] = "changed"
	browser.routes[0].LegacyProviders[0] = "changed"
	browser.routes[0].Provider = "changed"
	registry := runtime.subscriptions()
	if registry.providers["extra.old"].catalogID != "extra-catalog" || !registry.excluded["extra-plan"] || registry.aliases["changed"] != nil {
		t.Fatal("caller mutation escaped into the registry")
	}
	if err := runtime.Login("extra-site"); err != nil {
		t.Fatal(err)
	}
	for _, filter := range []string{"test-web", "extra.old", ""} {
		if entries, err := fetchAllSubscriptionUsage(t.Context(), runtime, filter); err != nil || len(entries) != 0 {
			t.Fatalf("unmetered service for %q: %+v, %v", filter, entries, err)
		}
	}
}

type gatedMeter struct {
	fixtureBrowser
	started chan string
	gates   map[string]chan struct{}
}

func (meter gatedMeter) AccountUsage(ctx context.Context, record *coreauth.Auth) (AccountUsage, error) {
	meter.started <- record.ID
	select {
	case <-meter.gates[record.ID]:
		if record.ID == "07.json" {
			return AccountUsage{}, errors.New("quota unavailable")
		}
		return AccountUsage{Plan: record.ID}, nil
	case <-ctx.Done():
		return AccountUsage{}, ctx.Err()
	}
}

func TestUsageKeepsOrderAndRunsQueuedAccountAfterFailure(t *testing.T) {
	meter := gatedMeter{webFixture().fixtureBrowser, make(chan string, 9), make(map[string]chan struct{})}
	runtime := fixtureRuntime(t, meter)
	for index := range 9 {
		id := fmt.Sprintf("%02d.json", index)
		meter.gates[id] = make(chan struct{})
		if _, err := runtime.accountStore().Save(t.Context(), fixtureAccount("extra-sdk", id)); err != nil {
			t.Fatal(err)
		}
	}
	result := make(chan []SubscriptionUsageEntry, 1)
	go func() {
		entries, err := runtime.AllSubscriptionUsage(t.Context())
		if err != nil {
			t.Errorf("usage: %v", err)
		}
		result <- entries
	}()
	for range 8 {
		if id := awaitResult(t, meter.started); id == "08.json" {
			t.Fatal("ninth account started before a slot was available")
		}
	}
	close(meter.gates["07.json"])
	if id := awaitResult(t, meter.started); id != "08.json" {
		t.Fatalf("queued account: %s", id)
	}
	for id, gate := range meter.gates {
		if id != "07.json" {
			close(gate)
		}
	}
	entries := awaitResult(t, result)
	if len(entries) != 9 || entries[7].Usage.Error != "quota unavailable" {
		t.Fatalf("failure not isolated: %+v", entries)
	}
	for index, entry := range entries {
		if entry.Usage.ID != fmt.Sprintf("%02d.json", index) || index != 7 && entry.Usage.Plan != entry.Usage.ID {
			t.Fatalf("result %d: %+v", index, entry)
		}
	}
}

func TestDeviceAdapterLoginReauthorizationAndCancelledSave(t *testing.T) {
	device := fixtureDevice{func(context.Context) (*coreauth.Auth, error) {
		return fixtureAccount("device-sdk", "device.json"), nil
	}}
	runtime := fixtureRuntime(t, device)
	codes := make(chan string, 2)
	runtime.emit = func(event string, data any) {
		if event == device.DeviceEvent() {
			codes <- data.(string)
		}
	}
	if err := runtime.Login("extra-device"); err != nil {
		t.Fatal(err)
	}
	if err := runtime.ReauthorizeAccount("device.json"); err != nil || len(codes) != 2 {
		t.Fatalf("device reauth: %v, emitted %d codes", err, len(codes))
	}
	started := make(chan struct{})
	device.login = func(ctx context.Context) (*coreauth.Auth, error) {
		close(started)
		<-ctx.Done()
		return fixtureAccount("device-sdk", "late.json"), nil
	}
	runtime = fixtureRuntime(t, device)
	result := make(chan error, 1)
	go func() { result <- runtime.Login("extra-device") }()
	awaitResult(t, started)
	runtime.CancelLogin()
	if err := awaitResult(t, result); err == nil || !strings.Contains(err.Error(), "已取消") {
		t.Fatalf("device cancellation: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Minute)
	defer cancel()
	started = make(chan struct{})
	go func() {
		_, err := runtime.loginWithSDK(ctx, runtime.subscriptions().logins["extra-device"], nil)
		result <- err
	}()
	awaitResult(t, started)
	cancel()
	if err := awaitResult(t, result); !errors.Is(err, context.Canceled) {
		t.Fatalf("SDK saved after cancellation: %v", err)
	}
	if _, err := os.Stat(filepath.Join(runtime.paths.Auth, "late.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("late credentials persisted: %v", err)
	}
}

func TestExtraSubscriptionsAcrossRuntimeAndCLI(t *testing.T) {
	device := fixtureDevice{func(context.Context) (*coreauth.Auth, error) {
		return fixtureAccount("device-sdk", "device.json"), nil
	}}
	runtime := fixtureRuntime(t, webFixture(), device, fixtureKey{})
	catalog := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(writer, `{
			"extra-catalog":{"models":{"addon":{"limit":{"context":123}},"ignored":{}}},
			"key-catalog":{"api":"https://key.example/v1","models":{"key-model":{"limit":{"context":456}}}},
			"extra-plan":{"api":"https://excluded.example/v1","models":{"excluded":{}}},
			"visible":{"api":"https://visible.example/v1","models":{"visible":{}}}
		}`)
	}))
	defer catalog.Close()
	runtime.catalog.sourceURL, runtime.catalog.client = catalog.URL, catalog.Client()
	templates, err := runtime.ProviderTemplates(true)
	if err != nil || len(templates) != 1 || templates[0].ID != "visible" {
		t.Fatalf("template exclusions: %+v, %v", templates, err)
	}
	for _, site := range []string{"extra-site", "extra-device"} {
		if err := runtime.Login(site); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := runtime.accountStore().Save(t.Context(), fixtureAccount("extra.old", "bad.json")); err != nil {
		t.Fatal(err)
	}
	groups, err := runtime.SubscriptionAccounts()
	if err != nil || len(groups["extra"]) != 2 || len(groups["extra-device"]) != 1 || groups["extra-key"] != nil {
		t.Fatalf("account grouping: %+v, %v", groups, err)
	}
	if _, err := runtime.AddCatalogSource("extra-key", "invalid"); err == nil {
		t.Fatal("key validation skipped")
	}
	key, err := runtime.AddCatalogSource("extra-key", fixtureAPIKey)
	if err != nil {
		t.Fatal(err)
	}
	if refreshed, err := runtime.RefreshAPISource(key.ID); err != nil || refreshed.ModelCount != 1 {
		t.Fatalf("key refresh: %+v, %v", refreshed, err)
	}
	for _, page := range []string{"all", "extra-key"} {
		if sources, err := runtime.APISources(page); err != nil || len(sources) != 1 || sources[0].ID != key.ID {
			t.Fatalf("sources for %s: %+v, %v", page, sources, err)
		}
	}
	entries, err := runtime.AllSubscriptionUsage(t.Context())
	if err != nil || len(entries) != 4 || entries[0].Usage.Error != "quota unavailable" || entries[0].Usage.Windows == nil ||
		entries[1].Usage.Plan != "extra-sdk" || entries[2].Usage.Plan != "device" || entries[3].Usage.Plan != "key" || entries[3].Label != MaskAPIKey(fixtureAPIKey) {
		t.Fatalf("ordered usage with isolated failure: %+v, %v", entries, err)
	}
	checks := []struct {
		alias, page, id, kind string
		count, contextLimit   int
	}{
		{" TEST-WEB ", "extra", "web.json", "oauth", 2, 123},
		{"test-device", "extra-device", "device.json", "device", 1, 0},
		{"test-key", "extra-key", key.ID, "api-key", 1, 456},
	}
	for _, check := range checks {
		filtered, err := fetchAllSubscriptionUsage(t.Context(), runtime, check.alias)
		if err != nil || len(filtered) != check.count || filtered[0].Service != check.page || filtered[check.count-1].Usage.ID != check.id {
			t.Fatalf("filter %s: %+v, %v", check.alias, filtered, err)
		}
		usage, err := runtime.AccountUsage(check.page)
		if err != nil || len(usage) != check.count || usage[check.count-1].Plan != filtered[check.count-1].Usage.Plan {
			t.Fatalf("page %s: %+v, %v", check.page, usage, err)
		}
	}
	models := newSyncHookRegistry()
	models.hook = newModelsDevSync(models, runtime.catalog)
	models.RegisterClient("web.json", "extra-sdk", []*cliproxy.ModelInfo{{ID: "base"}})
	merged, _ := models.GetModelsAndEpochForClient("web.json")
	if len(merged) != 2 || merged[0].ID != "base" || merged[1].ID != "addon" {
		t.Fatalf("supplement: %+v", merged)
	}
	global := cliproxy.GlobalModelRegistry()
	global.RegisterClient("web.json", "extra-sdk", merged)
	defer global.UnregisterClient("web.json")
	runtime.catalog.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Error("detail attempted network access")
		return nil, errors.New("offline")
	})}
	for _, check := range checks {
		detail, err := runtime.SubscriptionAccountDetail(check.page, check.id)
		if err != nil || detail.AuthKind != check.kind || detail.ID != check.id || strings.Contains(fmt.Sprint(detail), fixtureAPIKey) {
			t.Fatalf("offline detail: %+v, %v", detail, err)
		}
		if check.contextLimit > 0 && !slices.ContainsFunc(detail.ModelDetails, func(model APISourceModel) bool { return model.ContextLimit == check.contextLimit }) {
			t.Fatalf("missing cached metadata: %+v", detail)
		}
	}
	if _, err := runtime.SubscriptionAccountDetail("extra", "device.json"); err == nil {
		t.Fatal("detail crossed subscription boundary")
	}
}
