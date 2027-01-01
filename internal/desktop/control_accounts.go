package desktop

import (
	"regexp"
	"strings"
)

type ManagedAccount struct {
	Account
	Service  string `json:"service"`
	AuthKind string `json:"authKind"`
}

func (r *Runtime) ManagedAccounts(filter string) ([]ManagedAccount, error) {
	registry := r.subscriptions()
	target, ok := registry.resolve(filter)
	if !ok {
		return nil, NewAppError(ErrCodeUnsupportedProvider, "不支持的订阅服务", "", nil)
	}
	accounts, err := r.SubscriptionAccounts()
	if err != nil {
		return nil, err
	}
	sources, err := r.APISources("all")
	if err != nil {
		return nil, err
	}
	out := []ManagedAccount{}
	for _, svc := range registry.ordered {
		if target != nil && target != svc {
			continue
		}
		for _, a := range accounts[svc.id] {
			out = append(out, ManagedAccount{a, svc.id, svc.kind})
		}
		if svc.keyPlan != nil {
			for _, s := range sources {
				if s.Page == svc.id {
					out = append(out, ManagedAccount{Account{ID: s.ID, Provider: svc.id, Label: s.KeyMask}, svc.id, svc.kind})
				}
			}
		}
	}
	return out, nil
}

func (r *Runtime) ManageAccount(action, id string) (any, error) {
	accounts, err := r.ManagedAccounts("")
	if err != nil {
		return nil, err
	}
	for _, a := range accounts {
		if a.ID != id {
			continue
		}
		keyPlan := r.subscriptions().byID[a.Service].keyPlan != nil
		switch action {
		case "show":
			return r.SubscriptionAccountDetail(a.Service, id)
		case "refresh":
			if !keyPlan {
				return nil, NewAppError(ErrCodeUnsupportedProvider, "该账号不支持目录刷新", "", nil)
			}
			return r.RefreshAPISource(id)
		case "rm":
			if keyPlan {
				return a, r.DeleteAPISource(id)
			}
			return a, r.DeleteAccount(id)
		}
	}
	return nil, NewAppError(ErrCodeNotFound, "账号不存在", "", map[string]string{"resource": "account"})
}

var legacyKimiID = regexp.MustCompile(`(?i)^kimi(?:[-.]ai)?-\d{10,}\.json$`)

type LoginStart struct {
	Session string     `json:"session,omitempty"`
	Account *APISource `json:"account,omitempty"`
}

func (r *Runtime) StartLogin(service, site, key, reauthID string) (LoginStart, error) {
	registry := r.subscriptions()
	id := reauthID
	if id == "" {
		service = strings.ToLower(strings.TrimSpace(service))
		svc, _ := registry.resolve(service)
		if svc == nil {
			return LoginStart{}, NewAppError(ErrCodeUnsupportedProvider, "不支持的订阅服务", "", nil)
		}
		if svc.keyPlan != nil {
			if site != "" {
				return LoginStart{}, NewAppError("CLI_USAGE", "密钥订阅不支持站点参数", "", nil)
			}
			if key == "" {
				return LoginStart{}, NewAppError(ErrCodeEmptyAPIKey, "请先填写 API Key", "", nil)
			}
			source, err := r.AddCatalogSource(svc.id, key)
			return LoginStart{Account: &source}, err
		}
		if key != "" || len(svc.sites) == 0 {
			return LoginStart{}, NewAppError("CLI_USAGE", "此订阅不接受密钥", "", nil)
		}
		id = strings.ToLower(site)
		if id == "" {
			id = service
			if registry.logins[id].service == nil {
				if route, ok := registry.providers[id]; ok {
					id = route.LoginID
				} else {
					id = svc.sites[0]
				}
			}
		}
		if registry.logins[id].service != svc {
			return LoginStart{}, NewAppError(ErrCodeUnsupportedProvider, "不支持的订阅站点", "", nil)
		}
	} else if legacyKimiID.MatchString(id) {
		return LoginStart{}, errWrongAccount
	}
	session, err := r.BeginRemoteLogin(id, reauthID != "")
	return LoginStart{Session: session}, err
}
