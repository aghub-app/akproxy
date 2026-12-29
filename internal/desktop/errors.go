package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"akproxy/internal/updates"
)

// ErrorCode is the stable, machine-readable error identifier sent across the Wails boundary.
type ErrorCode string

const (
	ErrCodePortInUse           ErrorCode = "PORT_IN_USE"
	ErrCodeNoClientKeys        ErrorCode = "NO_CLIENT_KEYS"
	ErrCodeInvalidPort         ErrorCode = "INVALID_PORT"
	ErrCodeInvalidListenHost   ErrorCode = "INVALID_LISTEN_HOST"
	ErrCodeInvalidProxyURL     ErrorCode = "INVALID_PROXY_URL"
	ErrCodeRegionBlocked       ErrorCode = "REGION_BLOCKED"
	ErrCodeGitHubRateLimit     ErrorCode = "GITHUB_RATE_LIMIT"
	ErrCodeInvalidBaseURL      ErrorCode = "INVALID_BASE_URL"
	ErrCodeEmptyAPIKey         ErrorCode = "EMPTY_API_KEY"
	ErrCodeAuthInvalid         ErrorCode = "AUTH_INVALID"
	ErrCodeUpstreamUnreachable ErrorCode = "UPSTREAM_UNREACHABLE"
	ErrCodeUpstreamTimeout     ErrorCode = "UPSTREAM_TIMEOUT"
	ErrCodeTLSError            ErrorCode = "TLS_ERROR"
	ErrCodeNoModelsDetected    ErrorCode = "NO_MODELS_DETECTED"
	ErrCodeDuplicateSource     ErrorCode = "DUPLICATE_SOURCE"
	ErrCodeServiceNotRunning   ErrorCode = "SERVICE_NOT_RUNNING"
	ErrCodeServiceAlreadyUp    ErrorCode = "SERVICE_ALREADY_RUNNING"
	ErrCodeServiceStartTimeout ErrorCode = "SERVICE_START_TIMEOUT"
	ErrCodeInvalidCallback     ErrorCode = "INVALID_CALLBACK"
	ErrCodeLoginExpired        ErrorCode = "LOGIN_EXPIRED"
	ErrCodeLoginInProgress     ErrorCode = "LOGIN_IN_PROGRESS"
	ErrCodeLoginCancelled      ErrorCode = "LOGIN_CANCELLED"
	ErrCodeNotFound            ErrorCode = "NOT_FOUND"
	ErrCodeConfigRead          ErrorCode = "CONFIG_READ_FAILED"
	ErrCodeConfigWrite         ErrorCode = "CONFIG_WRITE_FAILED"
	ErrCodeCLIInstallFailed    ErrorCode = "CLI_INSTALL_FAILED"
	ErrCodeUnknown             ErrorCode = "UNKNOWN"
)

// FixAction identifies a safe, frontend-triggered recovery action for an AppError.
const (
	FixSwitchFreePort      = "switch_free_port"
	FixOpenSettingsService = "open_settings_service"
	FixOpenSettingsKeys    = "open_settings_keys"
	FixStartService        = "start_service"
)

// AppError is the structured error returned to the desktop renderer.
type AppError struct {
	Code    ErrorCode         `json:"code"`
	Message string            `json:"message"`
	Detail  string            `json:"detail,omitempty"`
	Params  map[string]string `json:"params,omitempty"`
	Fix     string            `json:"fix,omitempty"`
	cause   error
}

func (e *AppError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	if e.cause != nil {
		return e.cause.Error()
	}
	return string(e.Code)
}

func (e *AppError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.cause
}

// NewAppError creates a typed error with a standard code and optional fix hint.
func NewAppError(code ErrorCode, message string, fix string, params map[string]string) *AppError {
	return &AppError{
		Code:    code,
		Message: message,
		Params:  params,
		Fix:     fix,
	}
}

// WrapAppError wraps an underlying error with a typed code while keeping raw detail.
func WrapAppError(code ErrorCode, message string, fix string, params map[string]string, cause error) *AppError {
	detail := ""
	if cause != nil {
		detail = strings.TrimSpace(cause.Error())
	}
	return &AppError{
		Code:    code,
		Message: message,
		Detail:  detail,
		Params:  params,
		Fix:     fix,
		cause:   cause,
	}
}

var (
	bindPortPattern   = regexp.MustCompile(`:(\d{1,5})(?:\b|$)`)
	httpStatusPattern = regexp.MustCompile(`(?:HTTP\s*|返回\s*)(\d{3})`)
)

// ClassifyError converts any Go error into a structured AppError suitable for frontend
// localization and actionable recovery.
func ClassifyError(err error) *AppError {
	if err == nil {
		return nil
	}
	var existing *AppError
	if errors.As(err, &existing) && existing != nil {
		return existing
	}

	raw := strings.TrimSpace(err.Error())
	lower := strings.ToLower(raw)

	// Match the provider's specific code before treating an HTTP 403 as a bad key.
	if strings.Contains(lower, "unsupported_country_region_territory") ||
		(strings.Contains(lower, "code_exchange_failed") && strings.Contains(lower, "403") &&
			(strings.Contains(lower, "region") || strings.Contains(lower, "country") || strings.Contains(lower, "territory"))) {
		return NewAppError(ErrCodeRegionBlocked, "当前地区不受支持，请检查出站代理和节点地区", FixOpenSettingsService, nil)
	}

	var ghRateLimit *updates.RateLimitError
	if errors.As(err, &ghRateLimit) || errors.Is(err, updates.ErrRateLimited) ||
		strings.Contains(lower, "api rate limit exceeded") ||
		strings.Contains(lower, "secondary rate limit") ||
		strings.Contains(lower, "github rate limit") ||
		strings.Contains(raw, "GitHub 请求频率受限") {
		params := map[string]string{}
		if ghRateLimit != nil && !ghRateLimit.ResetAt.IsZero() {
			params["resetAt"] = ghRateLimit.ResetAt.Local().Format("15:04")
		}
		return WrapAppError(
			ErrCodeGitHubRateLimit,
			"GitHub 请求频率受限，请稍后重试或切换代理节点",
			FixOpenSettingsService,
			nonEmptyParams(params),
			err,
		)
	}

	// 1. OS / network typed errors
	if errors.Is(err, syscall.EADDRINUSE) ||
		strings.Contains(lower, "address already in use") ||
		strings.Contains(lower, "only one usage of each socket address") {
		params := map[string]string{}
		if match := bindPortPattern.FindStringSubmatch(raw); len(match) == 2 {
			params["port"] = match[1]
		}
		return WrapAppError(ErrCodePortInUse, raw, FixSwitchFreePort, nonEmptyParams(params), err)
	}

	if errors.Is(err, context.DeadlineExceeded) || isNetTimeout(err) ||
		strings.Contains(lower, "i/o timeout") ||
		strings.Contains(lower, "context deadline exceeded") ||
		strings.Contains(lower, "client.timeout exceeded") {
		return WrapAppError(ErrCodeUpstreamTimeout, raw, "", nil, err)
	}

	if strings.Contains(lower, "x509:") || strings.Contains(lower, "tls:") {
		return WrapAppError(ErrCodeTLSError, raw, "", nil, err)
	}

	if strings.Contains(lower, "no such host") ||
		strings.Contains(lower, "connection refused") ||
		strings.Contains(lower, "network is unreachable") ||
		strings.Contains(raw, "无法连接到目标地址") ||
		strings.Contains(raw, "无法读取模型列表") {
		return WrapAppError(ErrCodeUpstreamUnreachable, raw, "", nil, err)
	}

	// 2. Domain / validation errors
	switch {
	case strings.Contains(raw, "至少保留一把客户端密钥") || strings.Contains(raw, "没有客户端密钥"):
		return WrapAppError(ErrCodeNoClientKeys, raw, FixOpenSettingsKeys, nil, err)
	case strings.Contains(raw, "端口要在") || strings.Contains(raw, "1 到 65535 之间"):
		return WrapAppError(ErrCodeInvalidPort, raw, FixOpenSettingsService, nil, err)
	case strings.Contains(raw, "自定义监听地址") || strings.Contains(raw, "服务地址无效"):
		return WrapAppError(ErrCodeInvalidListenHost, raw, FixOpenSettingsService, nil, err)
	case strings.Contains(raw, "Base URL"):
		return WrapAppError(ErrCodeInvalidBaseURL, raw, "", nil, err)
	case strings.Contains(raw, "API Key 不能为空") || strings.Contains(raw, "缺少可用 API Key"):
		return WrapAppError(ErrCodeEmptyAPIKey, raw, "", nil, err)
	case strings.Contains(raw, "API Key 无效") || strings.Contains(raw, "无权限") || hasHTTPStatus(raw, "401", "403"):
		return WrapAppError(ErrCodeAuthInvalid, raw, "", nil, err)
	case strings.Contains(raw, "未探测到可用模型"):
		return WrapAppError(ErrCodeNoModelsDetected, raw, "", nil, err)
	case strings.Contains(raw, "已添加"):
		return WrapAppError(ErrCodeDuplicateSource, raw, "", nil, err)
	case strings.Contains(raw, "服务尚未启动") || strings.Contains(raw, "服务没有在运行"):
		return WrapAppError(ErrCodeServiceNotRunning, raw, FixStartService, nil, err)
	case strings.Contains(raw, "服务已经在运行"):
		return WrapAppError(ErrCodeServiceAlreadyUp, raw, "", nil, err)
	case strings.Contains(raw, "服务启动超时"):
		return WrapAppError(ErrCodeServiceStartTimeout, raw, FixOpenSettingsService, nil, err)
	case strings.Contains(raw, "已经有一个登录在进行"):
		return WrapAppError(ErrCodeLoginInProgress, raw, "", nil, err)
	case strings.Contains(raw, "登录已取消") || errors.Is(err, context.Canceled):
		return WrapAppError(ErrCodeLoginCancelled, raw, "", nil, err)
	case strings.Contains(raw, "不存在"):
		return WrapAppError(ErrCodeNotFound, raw, "", nil, err)
	case strings.Contains(raw, "读取配置失败") || strings.Contains(raw, "解析 API 上游列表失败") || strings.Contains(raw, "读取 API 上游列表失败"):
		return WrapAppError(ErrCodeConfigRead, raw, "", nil, err)
	case strings.Contains(raw, "写入") && strings.Contains(raw, "失败") || strings.Contains(raw, "保存") && strings.Contains(raw, "失败"):
		return WrapAppError(ErrCodeConfigWrite, raw, "", nil, err)
	case strings.Contains(raw, "akproxy 命令") || strings.Contains(raw, "终端 PATH"):
		return WrapAppError(ErrCodeCLIInstallFailed, raw, "", nil, err)
	}

	return &AppError{
		Code:    ErrCodeUnknown,
		Message: raw,
		cause:   err,
	}
}

// MarshalAppError serializes any Go error as a structured AppError JSON payload for Wails v3.
func MarshalAppError(err error) []byte {
	if err == nil {
		return nil
	}
	structured := ClassifyError(err)
	body, jsonErr := json.Marshal(structured)
	if jsonErr != nil {
		return nil
	}
	return body
}

func isNetTimeout(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

func hasHTTPStatus(raw string, codes ...string) bool {
	match := httpStatusPattern.FindStringSubmatch(raw)
	if len(match) != 2 {
		return false
	}
	for _, code := range codes {
		if match[1] == code {
			return true
		}
	}
	return false
}

func nonEmptyParams(params map[string]string) map[string]string {
	if len(params) == 0 {
		return nil
	}
	return params
}

func portInUseError(port int, cause error) *AppError {
	params := map[string]string{}
	if port > 0 {
		params["port"] = strconv.Itoa(port)
	}
	return WrapAppError(ErrCodePortInUse, "端口已被占用", FixSwitchFreePort, nonEmptyParams(params), cause)
}
