package desktop

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/auth"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
)

func (r *Runtime) reloadCoreAuth() {
	r.mu.Lock()
	manager := r.coreAuth
	running := r.running
	r.mu.Unlock()
	if !running || manager == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = manager.Load(ctx)
}

func (r *Runtime) accountStore() *auth.FileTokenStore {
	store := auth.NewFileTokenStore()
	store.SetBaseDir(r.paths.Auth)
	return store
}

func (r *Runtime) accountRecords() ([]*coreauth.Auth, error) {
	records, err := r.accountStore().List(context.Background())
	if err != nil {
		return nil, fmt.Errorf("读取账号失败: %w", err)
	}
	return records, nil
}

// SubscriptionAccounts reads the login directory once for the subscription list and details.
func (r *Runtime) SubscriptionAccounts() (map[string][]Account, error) {
	records, err := r.accountRecords()
	if err != nil {
		return nil, err
	}
	registry := r.subscriptions()
	out := make(map[string][]Account)
	for _, service := range registry.ordered {
		if service.keyPlan == nil {
			out[service.id] = []Account{}
		}
	}
	for _, record := range records {
		if record == nil {
			continue
		}
		service := registry.providers[record.Provider].service
		if service == nil {
			continue
		}
		account := Account{
			ID:       record.ID,
			Provider: record.Provider,
			Label:    accountLabel(record),
		}
		account.NeedsReauthorization = needsReauthorization(r.activeAccount(record.ID))
		out[service.id] = append(out[service.id], account)
	}
	return out, nil
}

func (r *Runtime) activeAccount(id string) *coreauth.Auth {
	r.mu.Lock()
	manager, running := r.coreAuth, r.running
	r.mu.Unlock()
	if !running || manager == nil {
		return nil
	}
	current, _ := manager.GetByID(id)
	return current
}

// DeleteAccount removes one browser-login file.
func (r *Runtime) DeleteAccount(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("没有指定账号")
	}
	if !filepath.IsLocal(id) {
		return fmt.Errorf("账号无效")
	}
	records, err := r.accountRecords()
	if err != nil {
		return err
	}
	found := false
	for _, record := range records {
		if record != nil && record.ID == id {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("账号不存在")
	}
	if err := os.Remove(filepath.Join(r.paths.Auth, id)); err != nil {
		return fmt.Errorf("删除账号失败: %w", err)
	}
	r.reloadCoreAuth()
	return nil
}

func accountLabel(record *coreauth.Auth) string {
	if record == nil {
		return ""
	}
	if record.Metadata != nil {
		if email, ok := record.Metadata["email"].(string); ok && strings.TrimSpace(email) != "" {
			return email
		}
		if username, ok := record.Metadata["username"].(string); ok && strings.TrimSpace(username) != "" {
			return username
		}
	}
	if strings.TrimSpace(record.Label) != "" {
		return record.Label
	}
	return record.ID
}
