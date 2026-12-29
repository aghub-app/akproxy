package desktop

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

// HomeSnapshot contains client-facing setup data, never upstream secrets.
type HomeSnapshot struct {
	CLICommand       string           `json:"cliCommand"`
	PublicURL        string           `json:"publicUrl,omitempty"`
	HasCredentials   bool             `json:"hasCredentials"`
	ClientKeys       []string         `json:"clientKeys"`
	ClientKeyEntries []ClientKeyEntry `json:"clientKeyEntries"`
	InstalledAgents  []string         `json:"installedAgents"`
	Status           Status           `json:"status"`
}

// Avoid rendering the entire model catalog on every Home poll. Only a
// migrated installation needs to discount shadowed YAML credentials.
func (r *Runtime) homeConfig() (*config.Config, bool, error) {
	r.editMu.Lock()
	defer r.editMu.Unlock()
	file, err := r.loadSourcesLocked()
	if err != nil {
		return nil, false, err
	}

	managed := slices.ContainsFunc(file.Sources, func(rec apiSourceRecord) bool { return len(rec.Endpoints) > 0 })
	if !managed && len(file.Legacy) > 0 {
		_, cfg, err := r.project(file)
		return cfg, false, err
	}
	cfg, err := loadConfig(r.paths.Config)
	return cfg, managed, err
}

func (r *Runtime) Home() (HomeSnapshot, error) {
	cfg, managed, err := r.homeConfig()
	if err != nil {
		return HomeSnapshot{}, err
	}
	status, err := r.Status()
	if err != nil {
		return HomeSnapshot{}, err
	}
	detectAgents := r.detectAgents
	if detectAgents == nil {
		detectAgents = DetectInstalledAgents
	}
	out := HomeSnapshot{
		CLICommand:       AppName(),
		PublicURL:        r.publicURL,
		Status:           status,
		HasCredentials:   managed || hasUpstreamKey(cfg),
		ClientKeys:       append([]string{}, cfg.APIKeys...),
		ClientKeyEntries: buildClientKeyEntries(r.paths.Root, cfg.APIKeys),
		InstalledAgents:  detectAgents(),
	}
	records, err := r.accountRecords()
	if err != nil {
		return HomeSnapshot{}, err
	}
	for _, record := range records {
		if record == nil {
			continue
		}
		if r.subscriptions().providers[record.Provider].service != nil {
			out.HasCredentials = true
			break
		}
	}
	if !out.HasCredentials {
		if service, err := r.Plugins(); err == nil {
			out.HasCredentials = service.Snapshot().HasLogin()
		}
	}
	return out, nil
}

func hasUpstreamKey(cfg *config.Config) bool {
	if hasNativeKey(cfg.CodexKey) || hasNativeKey(cfg.XAIKey) ||
		hasNativeKey(cfg.ClaudeKey) || hasNativeKey(cfg.GeminiKey) {
		return true
	}
	for _, provider := range cfg.OpenAICompatibility {
		for _, key := range provider.APIKeyEntries {
			if strings.TrimSpace(key.APIKey) != "" {
				return true
			}
		}
	}
	return false
}

func hasNativeKey[K interface{ GetAPIKey() string }](keys []K) bool {
	for _, key := range keys {
		if strings.TrimSpace(key.GetAPIKey()) != "" {
			return true
		}
	}
	return false
}

// HomeModels queries the actual client endpoint, using its current binding.
func (r *Runtime) HomeModels() ([]string, error) {
	home, err := r.Home()
	if err != nil {
		return nil, err
	}
	if !home.Status.Running {
		return nil, NewAppError(ErrCodeServiceNotRunning, "服务尚未启动", FixStartService, nil)
	}
	if len(home.ClientKeys) == 0 || home.ClientKeys[0] == "" {
		return nil, NewAppError(ErrCodeNoClientKeys, "没有客户端密钥", FixOpenSettingsKeys, nil)
	}
	return FetchModels(home.Status.Address, home.ClientKeys[0])
}

// ClientCredential is the saved proxy origin and the first client key.
func ClientCredential(configPath string) (string, string, error) {
	cfg, err := loadConfig(configPath)
	if err != nil {
		return "", "", err
	}
	address, _ := ClientURL(SavedListen(cfg))
	if address == "" {
		return "", "", NewAppError(ErrCodeInvalidListenHost, "服务地址无效", FixOpenSettingsService, nil)
	}
	for _, key := range cfg.APIKeys {
		key = strings.TrimSpace(key)
		if key != "" {
			return address, key, nil
		}
	}
	return "", "", NewAppError(ErrCodeNoClientKeys, "没有客户端密钥", FixOpenSettingsKeys, nil)
}

// FetchModels reads /v1/models from a running proxy.
func FetchModels(address, apiKey string) ([]string, error) {
	req, err := http.NewRequest(http.MethodGet, address+"/v1/models", nil)
	if err != nil {
		return nil, NewAppError(ErrCodeInvalidListenHost, "服务地址无效", FixOpenSettingsService, nil)
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	defer transport.CloseIdleConnections()
	client := &http.Client{Timeout: 5 * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(req)
	if err != nil {
		return nil, WrapAppError(ErrCodeModelsReadFailed, "无法读取模型列表，请检查服务连接与 TLS 证书", "", map[string]string{"reason": "connect"}, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
			return nil, NewAppError(ErrCodeAuthInvalid, fmt.Sprintf("读取模型列表失败（HTTP %d）", response.StatusCode), "", map[string]string{"status": strconv.Itoa(response.StatusCode)})
		}
		return nil, NewAppError(ErrCodeModelsReadFailed, fmt.Sprintf("读取模型列表失败（HTTP %d）", response.StatusCode), "", map[string]string{"status": strconv.Itoa(response.StatusCode)})
	}
	const maxBody = 4 << 20
	body, err := io.ReadAll(io.LimitReader(response.Body, maxBody+1))
	if err != nil || len(body) > maxBody {
		return nil, NewAppError(ErrCodeModelsReadFailed, "模型列表响应无法读取或过大", "", map[string]string{"reason": "size"})
	}
	var payload struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || payload.Data == nil {
		return nil, NewAppError(ErrCodeModelsReadFailed, "模型列表格式无效", "", map[string]string{"reason": "format"})
	}
	models := make([]string, 0, len(payload.Data))
	for _, model := range payload.Data {
		if strings.TrimSpace(model.ID) != "" {
			models = append(models, model.ID)
		}
	}
	slices.Sort(models)
	return slices.Compact(models), nil
}
