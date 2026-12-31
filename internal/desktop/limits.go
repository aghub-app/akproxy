package desktop

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const limitsTimeout = 15 * time.Second

type limitsClientKey struct{}

func limitsClient(ctx context.Context) *http.Client {
	if client, ok := ctx.Value(limitsClientKey{}).(*http.Client); ok && client != nil {
		return client
	}
	return Paths{}.OutboundClient(limitsTimeout)
}

// UsageWindow is one vendor rate-limit window. Used is the percent already consumed. Display-only wallets have no percentage.
type UsageWindow struct {
	Display         string  `json:"display,omitempty"`
	DisplayOnly     bool    `json:"displayOnly,omitempty"`
	Kind            string  `json:"kind"`
	Used            float64 `json:"used"`
	ResetsAt        string  `json:"resetsAt"`
	DurationSeconds int64   `json:"durationSeconds"`
}

// AccountUsage is the session-limit reading for one saved login.
type AccountUsage struct {
	ID           string        `json:"id"`
	Plan         string        `json:"plan"`
	Windows      []UsageWindow `json:"windows"`
	Extra        *UsageExtra   `json:"extra"`
	ResetCredits *int          `json:"resetCredits"`
	Error        string        `json:"error"`
	ErrorDetail  *AppError     `json:"errorDetail,omitempty"`
}

type UsageExtra struct {
	Amount   float64 `json:"amount"`
	Currency string  `json:"currency"`
	Kind     string  `json:"kind"`
}

func accessToken(metadata map[string]any) string {
	token := metadataString(metadata, "access_token")
	if token == "" {
		if nested, ok := metadata["token"].(map[string]any); ok {
			token = metadataString(nested, "access_token")
		}
	}
	return token
}

func keyRequest(ctx context.Context, endpoint, apiKey, userAgent string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, WrapAppError(ErrCodeQuotaUnavailable, "额度暂时读不到", "", nil, err)
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Accept", "application/json")
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	return req, nil
}

func keyLimits(ctx context.Context, endpoint, apiKey, userAgent string) ([]byte, int, error) {
	req, err := keyRequest(ctx, endpoint, apiKey, userAgent)
	if err != nil {
		return nil, 0, err
	}
	return limitsResponse(req)
}

func validateUsageKey(ctx context.Context, client *http.Client, apiKey, baseURL, name, endpoint, userAgent string) error {
	ctx = context.WithValue(ctx, limitsClientKey{}, client)
	_, status, err := keyLimits(ctx, endpoint, apiKey, userAgent)
	if err == nil {
		return nil
	}
	if status != http.StatusUnauthorized && status != http.StatusForbidden && baseURL != "" {
		req, err := keyRequest(ctx, strings.TrimRight(baseURL, "/")+"/models", apiKey, userAgent)
		if err == nil {
			attempt := executeModelsProbe(client, req, protocolOpenAI, baseURL)
			if attempt.err == nil {
				return nil
			}
			status = attempt.statusCode
		}
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return authStatusError(status)
	}
	return NewAppError(ErrCodeKeyValidationFailed, fmt.Sprintf("校验 %s API Key 失败，请检查密钥与网络", name), "", map[string]string{"provider": name})
}

func doLimits(req *http.Request) ([]byte, error) {
	body, _, err := limitsResponse(req)
	return body, err
}

func limitsResponse(req *http.Request) ([]byte, int, error) {
	client := limitsClient(req.Context())
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, WrapAppError(ErrCodeQuotaUnavailable, "额度暂时读不到", "", nil, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, resp.StatusCode, WrapAppError(ErrCodeQuotaUnavailable, "额度暂时读不到", "", nil, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp.StatusCode, quotaStatusError(resp.StatusCode)
	}
	return body, resp.StatusCode, nil
}

func jsonNumber(value any) (float64, bool) {
	switch number := value.(type) {
	case float64:
		return number, true
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(number), 64)
		return parsed, err == nil
	default:
		return 0, false
	}
}

func clampPercent(value float64) float64 {
	if value < 0 {
		return 0
	}
	if value > 100 {
		return 100
	}
	return value
}

func metadataString(metadata map[string]any, key string) string {
	if metadata == nil {
		return ""
	}
	text, ok := metadata[key].(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(text)
}

func objectField(metadata map[string]any, key string) (map[string]any, bool) {
	value, ok := metadata[key].(map[string]any)
	return value, ok
}

func numberField(metadata map[string]any, key string) (float64, bool) {
	switch value := metadata[key].(type) {
	case float64:
		return value, true
	case json.Number:
		parsed, err := value.Float64()
		return parsed, err == nil
	default:
		return 0, false
	}
}
