package desktop

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/auth"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

type Spec struct {
	ID, Name                  string
	Aliases, ExcludeTemplates []string
	CatalogByProvider         map[string]string
}

type BrowserRoute struct {
	LoginID, Provider string
	TokenHost         string // For system proxy exclusions during the SDK token exchange.
	LegacyProviders   []string
	Authenticator     auth.Authenticator
	CallbackPort      int
	CallbackPath      string
}

type Emit = func(string, any)
type Adapter interface{ Spec() Spec }
type Browser interface{ BrowserRoutes() []BrowserRoute }
type Device interface {
	DeviceAuth(emit Emit, client *http.Client) auth.Authenticator
	DeviceEvent() string
}
type KeyPlan interface {
	CatalogID() string
	ValidateKey(context.Context, *http.Client, string, CatalogProvider) error
}
type AccountMeter interface {
	AccountUsage(context.Context, *coreauth.Auth) (AccountUsage, error)
}
type KeyMeter interface {
	KeyUsage(context.Context, string) (AccountUsage, error)
}
type ModelSupplement interface{ SyncSpec() providerModelSyncSpec }

type subscription struct {
	id, name, kind, event, catalogID string
	sites, providers                 []string
	device                           Device
	remote                           remoteProvider
	keyPlan                          KeyPlan
	accountMeter                     AccountMeter
	keyMeter                         KeyMeter
}

type loginRoute struct {
	BrowserRoute
	service   *subscription
	catalogID string
}

type Registry struct {
	ordered           []*subscription
	byID, aliases     map[string]*subscription
	logins, providers map[string]loginRoute
	tracked, excluded map[string]bool
	syncSpecs         map[string]providerModelSyncSpec
}

func builtinSubscriptions() []Adapter {
	return []Adapter{
		codexSubscription{}, grokSubscription{}, claudeSubscription{}, geminiSubscription{}, kimiSubscription{},
		devinSubscription{}, metaSubscription{}, copilotSubscription{}, openCodeGoSubscription{}, commandCodeSubscription{},
	}
}

var defaultRegistry = func() *Registry {
	registry, err := NewRegistry(builtinSubscriptions()...)
	if err != nil {
		panic(err)
	}
	return registry
}()

func (runtime *Runtime) subscriptions() *Registry {
	if runtime.catalog != nil {
		return runtime.catalog.subscriptions
	}
	return defaultRegistry
}

func NewRegistry(adapters ...Adapter) (*Registry, error) {
	registry := &Registry{
		byID: make(map[string]*subscription), aliases: make(map[string]*subscription),
		logins: make(map[string]loginRoute), providers: make(map[string]loginRoute),
		tracked: make(map[string]bool), excluded: make(map[string]bool), syncSpecs: make(map[string]providerModelSyncSpec),
	}
	for _, adapter := range adapters {
		if adapter == nil {
			return nil, fmt.Errorf("nil subscription adapter")
		}
		spec := adapter.Spec()
		if !validID(spec.ID) || spec.ID == pageCustom || spec.ID == "all" || strings.TrimSpace(spec.Name) == "" || registry.byID[spec.ID] != nil {
			return nil, fmt.Errorf("invalid or duplicate subscription %q", spec.ID)
		}
		service := &subscription{id: spec.ID, name: spec.Name}
		routes, err := service.configure(adapter)
		if err != nil {
			return nil, err
		}
		if service.keyPlan != nil {
			registry.tracked[service.catalogID], registry.excluded[service.catalogID] = true, true
		}
		for _, route := range routes {
			if err := registry.indexRoute(service, route, spec.CatalogByProvider[route.Provider]); err != nil {
				return nil, err
			}
		}
		for provider, catalogID := range spec.CatalogByProvider {
			route := registry.providers[provider]
			if route.service != service || route.Provider != provider || !validID(catalogID) {
				return nil, fmt.Errorf("%s: invalid catalog mapping for %q", spec.ID, provider)
			}
		}
		for _, alias := range slices.Concat([]string{spec.ID}, spec.Aliases, service.sites, service.providers) {
			key := strings.ToLower(strings.TrimSpace(alias))
			if owner := registry.aliases[key]; key == "" || owner != nil && owner != service {
				return nil, fmt.Errorf("%s: invalid or ambiguous alias %q", spec.ID, alias)
			}
			registry.aliases[key] = service
		}
		for _, catalogID := range spec.ExcludeTemplates {
			if !validID(catalogID) {
				return nil, fmt.Errorf("%s: invalid template exclusion %q", spec.ID, catalogID)
			}
			registry.excluded[catalogID] = true
		}
		if supplement, ok := adapter.(ModelSupplement); ok {
			sync := supplement.SyncSpec()
			route := registry.providers[sync.provider]
			if route.service != service || route.Provider != sync.provider || !validID(sync.catalogProvider) ||
				route.catalogID != "" && route.catalogID != sync.catalogProvider || sync.isEligible == nil || sync.toModelInfo == nil {
				return nil, fmt.Errorf("%s: invalid model sync specification", spec.ID)
			}
			registry.syncSpecs[sync.provider] = sync
			registry.tracked[sync.catalogProvider] = true
		}
		registry.byID[spec.ID] = service
		registry.ordered = append(registry.ordered, service)
	}
	return registry, nil
}

func (service *subscription) configure(adapter Adapter) ([]BrowserRoute, error) {
	browser, _ := adapter.(Browser)
	service.device, _ = adapter.(Device)
	service.remote, _ = adapter.(remoteProvider)
	service.keyPlan, _ = adapter.(KeyPlan)
	service.accountMeter, _ = adapter.(AccountMeter)
	service.keyMeter, _ = adapter.(KeyMeter)
	if service.keyPlan != nil && service.accountMeter != nil || service.keyPlan == nil && service.keyMeter != nil {
		return nil, fmt.Errorf("%s: incompatible meter", service.id)
	}
	switch {
	case browser != nil && service.device == nil && service.keyPlan == nil:
		service.kind = "oauth"
		routes := browser.BrowserRoutes()
		if len(routes) == 0 {
			return nil, fmt.Errorf("%s: missing browser routes", service.id)
		}
		return routes, nil
	case browser == nil && service.device != nil && service.keyPlan == nil:
		service.kind, service.event = "device", service.device.DeviceEvent()
		authenticator := service.device.DeviceAuth(nil, nil)
		if authenticator == nil || strings.TrimSpace(service.event) == "" {
			return nil, fmt.Errorf("%s: missing device authenticator or event", service.id)
		}
		return []BrowserRoute{{LoginID: service.id, Provider: authenticator.Provider(), Authenticator: authenticator}}, nil
	case browser == nil && service.device == nil && service.keyPlan != nil:
		service.kind, service.catalogID = "api-key", service.keyPlan.CatalogID()
		if !validID(service.catalogID) {
			return nil, fmt.Errorf("%s: invalid catalog ID", service.id)
		}
		return nil, nil
	default:
		return nil, fmt.Errorf("%s: expected exactly one onboarding capability", service.id)
	}
}

func validID(id string) bool {
	return id != "" && id == strings.ToLower(strings.TrimSpace(id)) && !strings.ContainsAny(id, " \t\r\n")
}

func (registry *Registry) indexRoute(service *subscription, route BrowserRoute, catalogID string) error {
	if route.CallbackPort != 0 || route.CallbackPath != "" {
		if route.CallbackPort < 1 || route.CallbackPort > 65535 || !strings.HasPrefix(route.CallbackPath, "/") {
			return fmt.Errorf("%s: invalid callback for %q", service.id, route.LoginID)
		}
	}
	if !validID(route.LoginID) || registry.logins[route.LoginID].service != nil ||
		route.Authenticator == nil || route.Authenticator.Provider() != route.Provider {
		return fmt.Errorf("%s: invalid or duplicate login route %q", service.id, route.LoginID)
	}
	providers := append([]string{route.Provider}, route.LegacyProviders...)
	route.LegacyProviders = nil
	entry := loginRoute{route, service, catalogID}
	registry.logins[route.LoginID] = entry
	service.sites = append(service.sites, route.LoginID)
	for _, provider := range providers {
		if !validID(provider) || registry.providers[provider].service != nil {
			return fmt.Errorf("%s: invalid or duplicate provider %q", service.id, provider)
		}
		registry.providers[provider] = entry
		service.providers = append(service.providers, provider)
	}
	return nil
}
