package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	// Service & listener errors
	ErrCodePortInUse           ErrorCode = "PORT_IN_USE"
	ErrCodeNoAvailablePort     ErrorCode = "NO_AVAILABLE_PORT"
	ErrCodeNoClientKeys        ErrorCode = "NO_CLIENT_KEYS"
	ErrCodeDuplicateClientKey  ErrorCode = "DUPLICATE_CLIENT_KEY"
	ErrCodeInvalidPort         ErrorCode = "INVALID_PORT"
	ErrCodeInvalidListenHost   ErrorCode = "INVALID_LISTEN_HOST"
	ErrCodeInvalidListenScope  ErrorCode = "INVALID_LISTEN_SCOPE"
	ErrCodeInvalidProxyURL     ErrorCode = "INVALID_PROXY_URL"
	ErrCodeInvalidRouting      ErrorCode = "INVALID_ROUTING_STRATEGY"
	ErrCodeTLSCertRequired     ErrorCode = "TLS_CERT_REQUIRED"
	ErrCodeInvalidAuthDir      ErrorCode = "INVALID_AUTH_DIR"
	ErrCodeServiceNotRunning   ErrorCode = "SERVICE_NOT_RUNNING"
	ErrCodeServiceAlreadyUp    ErrorCode = "SERVICE_ALREADY_RUNNING"
	ErrCodeServiceStartFailed  ErrorCode = "SERVICE_START_FAILED"
	ErrCodeServiceStartTimeout ErrorCode = "SERVICE_START_TIMEOUT"
	ErrCodeServiceStopTimeout  ErrorCode = "SERVICE_STOP_TIMEOUT"

	// Upstream, network & probe errors
	ErrCodeRegionBlocked       ErrorCode = "REGION_BLOCKED"
	ErrCodeGitHubRateLimit     ErrorCode = "GITHUB_RATE_LIMIT"
	ErrCodeInvalidBaseURL      ErrorCode = "INVALID_BASE_URL"
	ErrCodeEmptyAPIKey         ErrorCode = "EMPTY_API_KEY"
	ErrCodeAuthInvalid         ErrorCode = "AUTH_INVALID"
	ErrCodeUpstreamUnreachable ErrorCode = "UPSTREAM_UNREACHABLE"
	ErrCodeUpstreamTimeout     ErrorCode = "UPSTREAM_TIMEOUT"
	ErrCodeTLSError            ErrorCode = "TLS_ERROR"
	ErrCodeNoModelsDetected    ErrorCode = "NO_MODELS_DETECTED"
	ErrCodeModelsReadFailed    ErrorCode = "MODELS_READ_FAILED"
	ErrCodeDuplicateSource     ErrorCode = "DUPLICATE_SOURCE"
	ErrCodeUnsupportedProvider ErrorCode = "UNSUPPORTED_PROVIDER"
	ErrCodeTemplateNotSelected ErrorCode = "TEMPLATE_NOT_SELECTED"
	ErrCodeTemplateNotProxy    ErrorCode = "TEMPLATE_NOT_PROXYABLE"
	ErrCodeCatalogUnavailable  ErrorCode = "CATALOG_UNAVAILABLE"
	ErrCodeKeyValidationFailed ErrorCode = "KEY_VALIDATION_FAILED"

	// Account & login errors
	ErrCodeInvalidCallback   ErrorCode = "INVALID_CALLBACK"
	ErrCodeLoginExpired      ErrorCode = "LOGIN_EXPIRED"
	ErrCodeLoginInProgress   ErrorCode = "LOGIN_IN_PROGRESS"
	ErrCodeLoginCancelled    ErrorCode = "LOGIN_CANCELLED"
	ErrCodeLoginFailed       ErrorCode = "LOGIN_FAILED"
	ErrCodeDeviceCodeExpired ErrorCode = "DEVICE_CODE_EXPIRED"
	ErrCodeDeviceAuthDenied  ErrorCode = "DEVICE_AUTH_DENIED"
	ErrCodeAccountMismatch   ErrorCode = "ACCOUNT_MISMATCH"
	ErrCodeInvalidAccount    ErrorCode = "INVALID_ACCOUNT"
	ErrCodeAccountReadFailed ErrorCode = "ACCOUNT_READ_FAILED"
	ErrCodeAccountDelFailed  ErrorCode = "ACCOUNT_DELETE_FAILED"
	ErrCodeNotFound          ErrorCode = "NOT_FOUND"

	// Quota errors
	ErrCodeQuotaNoToken        ErrorCode = "QUOTA_NO_TOKEN"
	ErrCodeQuotaUnavailable    ErrorCode = "QUOTA_UNAVAILABLE"
	ErrCodeQuotaNoWindows      ErrorCode = "QUOTA_NO_WINDOWS"
	ErrCodeQuotaParseFailed    ErrorCode = "QUOTA_PARSE_FAILED"
	ErrCodeSubscriptionExpired ErrorCode = "SUBSCRIPTION_EXPIRED"

	// App, config, CLI & updater errors
	ErrCodeAppNotReady           ErrorCode = "APP_NOT_READY"
	ErrCodeInvalidLanguage       ErrorCode = "INVALID_LANGUAGE"
	ErrCodeInvalidCheckInterval  ErrorCode = "INVALID_CHECK_INTERVAL"
	ErrCodeUpdateSystemPackage   ErrorCode = "UPDATE_SYSTEM_PACKAGE"
	ErrCodeUpdateDevBuild        ErrorCode = "UPDATE_DEV_BUILD"
	ErrCodeUpdateBusy            ErrorCode = "UPDATE_BUSY"
	ErrCodeUpdateMissingChecksum ErrorCode = "UPDATE_MISSING_CHECKSUM"
	ErrCodeConfigRead            ErrorCode = "CONFIG_READ_FAILED"
	ErrCodeConfigWrite           ErrorCode = "CONFIG_WRITE_FAILED"
	ErrCodeCLIInstallFailed      ErrorCode = "CLI_INSTALL_FAILED"
	ErrCodePlugin                ErrorCode = "PLUGIN_ERROR"
	ErrCodeUnknown               ErrorCode = "UNKNOWN"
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

var bindPortPattern = regexp.MustCompile(`:(\d{1,5})(?:\b|$)`)

// ClassifyError converts any Go error into a structured AppError suitable for frontend
// localization and actionable recovery. Domain errors constructed as *AppError pass
// through directly without brittle substring matching; only external OS, network, SDK,
// and updater errors are classified here.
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

	// 1. Typed errors from sibling internal packages
	var ghRateLimit *updates.RateLimitError
	if errors.As(err, &ghRateLimit) || errors.Is(err, updates.ErrRateLimited) ||
		strings.Contains(lower, "api rate limit exceeded") ||
		strings.Contains(lower, "secondary rate limit") ||
		strings.Contains(lower, "github rate limit") {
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

	if errors.Is(err, updates.ErrMissingChecksum) {
		return WrapAppError(ErrCodeUpdateMissingChecksum, "更新缺少有效的 SHA-256 校验信息", "", nil, err)
	}

	// 2. External provider / SDK errors
	if strings.Contains(lower, "unsupported_country_region_territory") ||
		(strings.Contains(lower, "code_exchange_failed") && strings.Contains(lower, "403") &&
			(strings.Contains(lower, "region") || strings.Contains(lower, "country") || strings.Contains(lower, "territory"))) {
		return NewAppError(ErrCodeRegionBlocked, "当前地区不受支持，请检查出站代理和节点地区", FixOpenSettingsService, nil)
	}

	// 3. OS / network typed errors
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

	if errors.Is(err, context.Canceled) {
		return WrapAppError(ErrCodeLoginCancelled, raw, "", nil, err)
	}

	if strings.Contains(lower, "x509:") || strings.Contains(lower, "tls:") {
		return WrapAppError(ErrCodeTLSError, raw, "", nil, err)
	}

	if strings.Contains(lower, "no such host") ||
		strings.Contains(lower, "connection refused") ||
		strings.Contains(lower, "network is unreachable") {
		return WrapAppError(ErrCodeUpstreamUnreachable, raw, "", nil, err)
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

func authStatusError(status int) *AppError {
	return NewAppError(
		ErrCodeAuthInvalid,
		fmt.Sprintf("API Key 无效或无权限（HTTP %d）", status),
		"",
		map[string]string{"status": strconv.Itoa(status)},
	)
}

func quotaStatusError(status int) *AppError {
	return NewAppError(
		ErrCodeQuotaUnavailable,
		fmt.Sprintf("额度接口返回 %d", status),
		"",
		map[string]string{"status": strconv.Itoa(status)},
	)
}
