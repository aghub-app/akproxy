package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	customProbeTimeout  = 12 * time.Second
	customProbeMaxBytes = 4 << 20

	protocolOpenAI    = "openai"
	protocolAnthropic = "anthropic"
	protocolMulti     = "multi"
)

// NormalizedCustomURL holds foolproof-normalized endpoints derived from user input.
type NormalizedCustomURL struct {
	CleanBase        string
	OpenAICandidates []string
	AnthropicBase    string
	HintAnthropic    bool
	Host             string
}

// CustomProbeResult is the winning protocol, normalized BaseURL, and discovered models.
type CustomProbeResult struct {
	Protocol string
	BaseURL  string
	Models   []string
}

var (
	pastedEndpointSuffixes = []string{
		"/chat/completions",
		"/messages/count_tokens",
		"/completions",
		"/responses",
		"/messages",
		"/embeddings",
		"/models",
	}
	versionSegmentPattern = regexp.MustCompile(`(?i)^v\d+([a-z0-9_-]*)?$`)
)

// NormalizeCustomBaseURL cleans and normalizes a user-supplied Base URL for OpenAI/Anthropic probing.
func NormalizeCustomBaseURL(raw string) (NormalizedCustomURL, error) {
	text := strings.TrimSpace(raw)
	text = strings.Trim(text, "\"'`")
	text = strings.TrimSpace(text)
	if text == "" {
		return NormalizedCustomURL{}, NewAppError(ErrCodeInvalidBaseURL, "Base URL 不能为空", "", map[string]string{"reason": "empty"})
	}

	if !strings.Contains(text, "://") {
		if isLocalAddress(text) {
			text = "http://" + text
		} else {
			text = "https://" + text
		}
	}

	parsed, err := url.Parse(text)
	if err != nil {
		return NormalizedCustomURL{}, NewAppError(ErrCodeInvalidBaseURL, "Base URL 格式无效", "", map[string]string{"reason": "format"})
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return NormalizedCustomURL{}, NewAppError(ErrCodeInvalidBaseURL, "Base URL 仅支持 http 或 https", "", map[string]string{"reason": "scheme"})
	}
	if parsed.User != nil {
		return NormalizedCustomURL{}, NewAppError(ErrCodeInvalidBaseURL, "Base URL 不能包含凭据", "", map[string]string{"reason": "format"})
	}
	if strings.TrimSpace(parsed.Host) == "" {
		return NormalizedCustomURL{}, NewAppError(ErrCodeInvalidBaseURL, "Base URL 缺少主机名", "", map[string]string{"reason": "host"})
	}

	parsed.Scheme = scheme
	parsed.RawQuery = ""
	parsed.Fragment = ""

	path := strings.TrimRight(parsed.Path, "/")
	hintAnthropic := false
	for {
		lower := strings.ToLower(path)
		stripped := false
		for _, suffix := range pastedEndpointSuffixes {
			if strings.HasSuffix(lower, suffix) {
				if suffix == "/messages" || suffix == "/messages/count_tokens" {
					hintAnthropic = true
				}
				path = strings.TrimRight(path[:len(path)-len(suffix)], "/")
				stripped = true
				break
			}
		}
		if !stripped {
			break
		}
	}

	parsed.Path = path
	cleanBase := strings.TrimRight(parsed.String(), "/")

	// Build OpenAI candidates: preserve explicit versioned paths (e.g. /v1, /v2, /api/paas/v4);
	// otherwise probe /v1 first and direct base as fallback.
	var openAICandidates []string
	if hasTrailingVersionSegment(path) {
		openAICandidates = []string{cleanBase}
	} else {
		openAICandidates = []string{cleanBase + "/v1", cleanBase}
	}

	// CLIProxyAPI's ClaudeExecutor always appends "/v1/messages?beta=true" to ClaudeKey.BaseURL,
	// so strip any trailing "/v1" from the stored Anthropic base URL.
	anthropicBase := stripTrailingV1(cleanBase)

	return NormalizedCustomURL{
		CleanBase:        cleanBase,
		OpenAICandidates: openAICandidates,
		AnthropicBase:    anthropicBase,
		HintAnthropic:    hintAnthropic,
		Host:             parsed.Host,
	}, nil
}

func isLocalAddress(raw string) bool {
	hostPart := raw
	if idx := strings.IndexAny(hostPart, "/?#"); idx >= 0 {
		hostPart = hostPart[:idx]
	}
	lower := strings.ToLower(strings.TrimSpace(hostPart))
	if strings.HasPrefix(lower, "localhost") ||
		strings.HasPrefix(lower, "127.0.0.1") ||
		strings.HasPrefix(lower, "0.0.0.0") ||
		strings.HasPrefix(lower, "[::1]") ||
		lower == "::1" {
		return true
	}
	hostname := lower
	if idx := strings.LastIndex(hostname, ":"); idx > 0 && !strings.Contains(hostname, "]") {
		hostname = hostname[:idx]
	}
	return strings.HasSuffix(hostname, ".local")
}

func hasTrailingVersionSegment(path string) bool {
	trimmed := strings.Trim(path, "/")
	if trimmed == "" {
		return false
	}
	parts := strings.Split(trimmed, "/")
	last := parts[len(parts)-1]
	return versionSegmentPattern.MatchString(last)
}

func stripTrailingV1(base string) string {
	trimmed := strings.TrimRight(base, "/")
	lower := strings.ToLower(trimmed)
	if strings.HasSuffix(lower, "/v1") {
		return strings.TrimRight(trimmed[:len(trimmed)-3], "/")
	}
	return trimmed
}

type probeAttempt struct {
	protocol   string
	baseURL    string
	models     []string
	statusCode int
	err        error
}

// ProbeCustomEndpoint concurrently probes OpenAI and Anthropic formats and picks the best result.
func ProbeCustomEndpoint(ctx context.Context, client *http.Client, apiKey, rawBaseURL string) (CustomProbeResult, error) {
	result, _, err := probeEndpointInternal(ctx, client, apiKey, rawBaseURL, false)
	if err != nil {
		return CustomProbeResult{}, err
	}
	return result, nil
}

// ProbeTemplateEndpoint probes a models.dev template endpoint first.
// On 401/403 or unreachable host it returns an error; if the server responded with HTTP
// but does not expose a compatible /models list, it returns fallbackToCatalog=true.
func ProbeTemplateEndpoint(ctx context.Context, client *http.Client, apiKey string, catalog CatalogProvider) (CustomProbeResult, bool, error) {
	hintAnthropic := strings.Contains(strings.ToLower(strings.TrimSpace(catalog.NPM)), "anthropic")
	result, attempts, err := probeEndpointInternal(ctx, client, apiKey, catalog.API, hintAnthropic)
	if err == nil {
		return result, false, nil
	}
	if len(attempts) == 0 {
		return CustomProbeResult{}, false, err
	}
	for _, a := range attempts {
		if a.statusCode == http.StatusUnauthorized || a.statusCode == http.StatusForbidden {
			return CustomProbeResult{}, false, authStatusError(a.statusCode)
		}
	}
	hasHTTP := false
	for _, a := range attempts {
		if a.statusCode > 0 {
			hasHTTP = true
			break
		}
	}
	if !hasHTTP {
		return CustomProbeResult{}, false, NewAppError(ErrCodeUpstreamUnreachable, "无法连接到目标地址，请检查 Base URL 与网络", "", nil)
	}
	return CustomProbeResult{}, true, nil
}

func probeEndpointInternal(ctx context.Context, client *http.Client, apiKey, rawBaseURL string, forceHintAnthropic bool) (CustomProbeResult, []probeAttempt, error) {
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return CustomProbeResult{}, nil, NewAppError(ErrCodeEmptyAPIKey, "API Key 不能为空", "", nil)
	}
	norm, err := NormalizeCustomBaseURL(rawBaseURL)
	if err != nil {
		return CustomProbeResult{}, nil, err
	}
	if forceHintAnthropic {
		norm.HintAnthropic = true
	}
	if client == nil {
		client = Paths{}.OutboundClient(customProbeTimeout)
	}

	probeCtx, cancel := context.WithTimeout(ctx, customProbeTimeout)
	defer cancel()

	var (
		wg            sync.WaitGroup
		openAIResults = make([]probeAttempt, len(norm.OpenAICandidates))
		anthropicRes  probeAttempt
	)

	for i, candidate := range norm.OpenAICandidates {
		wg.Go(func() {
			openAIResults[i] = probeOpenAIModels(probeCtx, client, candidate, apiKey)
		})
	}

	wg.Go(func() {
		anthropicRes = probeAnthropicModels(probeCtx, client, norm.AnthropicBase, apiKey)
	})

	wg.Wait()

	var bestOpenAI *probeAttempt
	for i := range openAIResults {
		if openAIResults[i].err == nil && len(openAIResults[i].models) > 0 {
			bestOpenAI = &openAIResults[i]
			break
		}
	}
	var bestAnthropic *probeAttempt
	if anthropicRes.err == nil && len(anthropicRes.models) > 0 {
		bestAnthropic = &anthropicRes
	}

	attempts := append(openAIResults, anthropicRes)

	if bestOpenAI != nil && bestAnthropic != nil {
		if norm.HintAnthropic {
			return CustomProbeResult{
				Protocol: protocolAnthropic,
				BaseURL:  bestAnthropic.baseURL,
				Models:   bestAnthropic.models,
			}, attempts, nil
		}
		return CustomProbeResult{
			Protocol: protocolOpenAI,
			BaseURL:  bestOpenAI.baseURL,
			Models:   bestOpenAI.models,
		}, attempts, nil
	}
	if bestOpenAI != nil {
		return CustomProbeResult{
			Protocol: protocolOpenAI,
			BaseURL:  bestOpenAI.baseURL,
			Models:   bestOpenAI.models,
		}, attempts, nil
	}
	if bestAnthropic != nil {
		return CustomProbeResult{
			Protocol: protocolAnthropic,
			BaseURL:  bestAnthropic.baseURL,
			Models:   bestAnthropic.models,
		}, attempts, nil
	}

	return CustomProbeResult{}, attempts, summarizeProbeFailure(attempts)
}

func probeOpenAIModels(ctx context.Context, client *http.Client, baseURL, apiKey string) probeAttempt {
	endpoint := strings.TrimRight(baseURL, "/") + "/models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return probeAttempt{protocol: protocolOpenAI, baseURL: baseURL, err: err}
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Accept", "application/json")
	return executeModelsProbe(client, req, protocolOpenAI, baseURL)
}

func probeAnthropicModels(ctx context.Context, client *http.Client, anthropicBase, apiKey string) probeAttempt {
	endpoint := strings.TrimRight(anthropicBase, "/") + "/v1/models"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return probeAttempt{protocol: protocolAnthropic, baseURL: anthropicBase, err: err}
	}
	req.Header.Set("x-api-key", apiKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("Accept", "application/json")
	return executeModelsProbe(client, req, protocolAnthropic, anthropicBase)
}

func executeModelsProbe(client *http.Client, req *http.Request, protocol, baseURL string) probeAttempt {
	resp, err := client.Do(req)
	if err != nil {
		return probeAttempt{protocol: protocol, baseURL: baseURL, err: err}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, customProbeMaxBytes+1))
	if err != nil {
		return probeAttempt{protocol: protocol, baseURL: baseURL, statusCode: resp.StatusCode, err: err}
	}
	if len(body) > customProbeMaxBytes {
		return probeAttempt{protocol: protocol, baseURL: baseURL, statusCode: resp.StatusCode, err: NewAppError(ErrCodeModelsReadFailed, "响应过大", "", map[string]string{"reason": "size"})}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return probeAttempt{
			protocol:   protocol,
			baseURL:    baseURL,
			statusCode: resp.StatusCode,
			err:        fmt.Errorf("HTTP %d", resp.StatusCode),
		}
	}
	models, err := parseModelIDList(body)
	if err != nil {
		return probeAttempt{protocol: protocol, baseURL: baseURL, statusCode: resp.StatusCode, err: err}
	}
	return probeAttempt{
		protocol:   protocol,
		baseURL:    baseURL,
		models:     models,
		statusCode: resp.StatusCode,
	}
}

func parseModelIDList(body []byte) ([]string, error) {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, NewAppError(ErrCodeModelsReadFailed, "模型列表格式无效", "", map[string]string{"reason": "format"})
	}

	if rawData, ok := payload["data"]; ok {
		var items []struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(rawData, &items); err == nil {
			out := make([]string, 0, len(items))
			for _, item := range items {
				if id := strings.TrimSpace(item.ID); id != "" {
					out = append(out, id)
				}
			}
			slices.Sort(out)
			return slices.Compact(out), nil
		}
	}

	if rawModels, ok := payload["models"]; ok {
		var objs []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if err := json.Unmarshal(rawModels, &objs); err == nil {
			out := make([]string, 0, len(objs))
			for _, item := range objs {
				id := strings.TrimSpace(item.ID)
				if id == "" {
					id = strings.TrimSpace(item.Name)
				}
				if id != "" {
					out = append(out, id)
				}
			}
			slices.Sort(out)
			return slices.Compact(out), nil
		}
		var names []string
		if err := json.Unmarshal(rawModels, &names); err == nil {
			out := make([]string, 0, len(names))
			for _, name := range names {
				if id := strings.TrimSpace(name); id != "" {
					out = append(out, id)
				}
			}
			slices.Sort(out)
			return slices.Compact(out), nil
		}
	}

	return nil, NewAppError(ErrCodeModelsReadFailed, "模型列表格式无效", "", map[string]string{"reason": "format"})
}

func summarizeProbeFailure(attempts []probeAttempt) error {
	for _, a := range attempts {
		if a.statusCode == http.StatusUnauthorized || a.statusCode == http.StatusForbidden {
			return authStatusError(a.statusCode)
		}
	}
	for _, a := range attempts {
		if a.statusCode >= 200 && a.statusCode < 300 && a.err == nil && len(a.models) == 0 {
			return NewAppError(ErrCodeNoModelsDetected, "未探测到可用模型，请检查 Base URL 与 API Key", "", nil)
		}
	}
	hasHTTP := false
	for _, a := range attempts {
		if a.statusCode > 0 {
			hasHTTP = true
			break
		}
	}
	if !hasHTTP {
		return NewAppError(ErrCodeUpstreamUnreachable, "无法连接到目标地址，请检查 Base URL 与网络", "", nil)
	}
	return NewAppError(ErrCodeNoModelsDetected, "未探测到可用模型，请检查 Base URL 与 API Key", "", nil)
}
