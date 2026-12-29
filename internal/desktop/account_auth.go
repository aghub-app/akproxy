package desktop

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

var errWrongAccount = NewAppError(ErrCodeAccountMismatch, "重新授权得到的不是所选账号，请在浏览器中选择原账号", "", nil)

type reauthTarget struct {
	ID       string
	Provider string
}

type sameAccountStore struct {
	coreauth.Store
	target  reauthTarget
	authDir string
}

func (s sameAccountStore) Save(ctx context.Context, record *coreauth.Auth) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if record == nil || record.ID != s.target.ID || record.Provider != s.target.Provider {
		return "", errWrongAccount
	}
	if s.authDir != "" {
		if _, err := os.Stat(filepath.Join(s.authDir, s.target.ID)); err != nil {
			return "", WrapAppError(ErrCodeNotFound, "原账号已不存在", "", map[string]string{"resource": "original_account"}, err)
		}
		record.FileName = s.target.ID
		if record.Attributes != nil {
			delete(record.Attributes, coreauth.AttributePath)
		}
	}
	return s.Store.Save(ctx, record)
}

func needsReauthorization(record *coreauth.Auth) bool {
	if record == nil || record.Status != coreauth.StatusError {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(record.StatusMessage)) {
	case "unauthorized", "unauthorized (refresh token invalid)", "invalid_grant":
		return true
	default:
		return false
	}
}

// Match the SDK builder's initial routing selector when supplying our manager.
func authSelector(cfg *config.Config) coreauth.Selector {
	var selector coreauth.Selector = &coreauth.RoundRobinSelector{}
	switch strings.ToLower(strings.TrimSpace(cfg.Routing.Strategy)) {
	case "weighted-round-robin", "weightedroundrobin", "wrr":
		selector = &coreauth.WeightedRoundRobinSelector{}
	case "fill-first", "fillfirst", "ff":
		selector = &coreauth.FillFirstSelector{}
	}
	if !cfg.Routing.SessionAffinity {
		return selector
	}
	ttl := time.Hour
	if value, err := time.ParseDuration(strings.TrimSpace(cfg.Routing.SessionAffinityTTL)); err == nil && value > 0 {
		ttl = max(value, time.Second)
	}
	subagents := true
	if cfg.Routing.SessionAffinitySubagents != nil {
		subagents = *cfg.Routing.SessionAffinitySubagents
	}
	rebindOn := coreauth.SessionAffinityRebindOnAny
	switch strings.ToLower(strings.TrimSpace(cfg.Routing.SessionAffinityRebindOn)) {
	case coreauth.SessionAffinityRebindOnQuota:
		rebindOn = coreauth.SessionAffinityRebindOnQuota
	case coreauth.SessionAffinityRebindOnNever:
		rebindOn = coreauth.SessionAffinityRebindOnNever
	}
	return coreauth.NewSessionAffinitySelectorWithConfig(coreauth.SessionAffinityConfig{
		Fallback:         selector,
		TTL:              ttl,
		SubagentAffinity: &subagents,
		RebindOn:         rebindOn,
		RebindOnModels:   coreauth.NormalizeSessionAffinityRebindOnModels(cfg.Routing.SessionAffinityRebindOnModels),
	})
}
