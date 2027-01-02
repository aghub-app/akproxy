# ADR: Structured Application Errors & Actionable Frontend Recovery

## Context

Previously, Go desktop methods returned plain `error` strings (often wrapping raw OS errors such as `bind: address already in use` or `net/http` failures). The frontend rendered raw strings via `errorText()` and scattered per-mutation `onError` toast callbacks across components. This created three problems:

1. Low-level Go / OS error strings leaked directly to users without human-readable guidance.
2. Recoverable failures (most notably `PORT_IN_USE`) could not offer one-click remediation directly inside the error toast or status banner.
3. Unhandled React render or router errors had no `ErrorBoundary` fallback, risking a blank desktop window.

## Decision

### 1. Origin-typed `AppError` and standard `ErrorCode` in Go

Define `ErrorCode`, `FixAction`, and `AppError` in `internal/desktop/errors.go`:

- `AppError` carries:
  - `code`: stable machine-readable enum covering service/listener, upstream/network/probe, account/login, quota, and app/config/CLI/updater failures (plus `UNKNOWN` fallback).
  - `message`: concise fallback message.
  - `detail`: optional diagnostic text for debugging.
  - `params`: optional key-value map (e.g., `port`, `provider`, `status`, `reason`, `resource`, `kind`, `resetAt`, `maxHours`, `env`).
  - `fix`: optional actionable remediation identifier (`switch_free_port`, `open_settings_service`, `open_settings_keys`, `start_service`).
- **Construct typed errors at the point of origin**: all user-facing errors in `internal/desktop` and `package main` are constructed directly via `NewAppError` / `WrapAppError` with an explicit `ErrorCode` and `params` instead of raw Chinese `errors.New` / `fmt.Errorf` strings.
- `ClassifyError(err)` passes existing `*AppError` values (including wrapped ones via `errors.As`) straight through without brittle Chinese substring matching, and classifies only external OS, network, SDK, and sibling-package errors (`updates.RateLimitError`, `updates.ErrRateLimited`, `updates.ErrMissingChecksum`, `syscall.EADDRINUSE`, `context.DeadlineExceeded`, `context.Canceled`, TLS/DNS/connection errors, region-blocked token exchanges).
- `REGION_BLOCKED` takes precedence over generic authorization errors for a region-denied token exchange. It and `INVALID_PROXY_URL` link to service settings and omit raw provider responses or proxy credentials.
- `GITHUB_RATE_LIMIT` takes precedence over generic HTTP 403 authorization errors for GitHub API rate-limit responses (HTTP 403 with `X-RateLimit-Remaining: 0` or rate-limit body, and HTTP 429). It carries optional `params.resetAt` and `fix: open_settings_service`, and `UpdatePrefsStatus.lastError` exposes structured update failures to the update card.
- `Status`, `UpdatePrefsStatus`, `AccountUsage`, and `CLIStatus` carry structured `*AppError` fields (`errorDetail` / `lastError`) alongside legacy `error` strings so asynchronous runtime, update, quota, and CLI install failures retain their code, parameters, and fix action across polling, events, and tray views.
- `Runtime.SwitchToAvailablePort()` (exposed via `App.SwitchToAvailablePort()`) finds an open TCP port on the configured listen host, persists it into `config.yaml`, and starts the proxy.

### 2. Native Wails v3 error marshaling

Register `desktop.MarshalAppError` on the App service in both desktop and server builds. Wails v3.2.0 selects the service marshaler when binding methods. Relying on the application option alone can fall back to ordinary JSON encoding and lose the code of a wrapped error. The renderer reads `RuntimeError.cause` without changing method signatures. Desktop status events carry `errorDetail` even when the snapshot itself fails. Server events remain payload-free.

### 3. Exhaustive frontend formatting, actionable toasts, error boundaries, and automated guards

- `frontend/src/lib/errors.ts` parses structured `AppError` payloads (from Wails `RuntimeError.cause`, `Status.errorDetail`, `AccountUsage.errorDetail`, `CLIStatus.errorDetail`, `UpdatePrefsStatus.lastError`, or JSON strings) and maps every generated `ErrorCode` (excluding `UNKNOWN`) through an exhaustive `Record<KnownErrorCode, Rule[]>` table. The renderer and Go CLI both select the first matching parameter rule in `internal/i18n/errors.json` and use its Chinese template and English translation. Known codes format strictly from `code` + `params` + `translate(..., locale, values)` and never leak raw Go `message` strings. The type checker guards missing codes after binding regeneration. The enum parity test also detects obsolete entries.
- `frontend/src/components/error-message.tsx` (`<ErrorMessage />` and `<ErrorDetailDisclosure />`) provides global progressive disclosure for raw error details across toasts (`error-toast.ts`), inline/page `ReadStatus`, Home stopped states, header status banners, subscription/tray quota cards, `UpdateCard`, and `AppErrorBoundary`. By default only the calm formatted human-readable `title` is displayed; when a distinct non-empty `detail` exists (sanitized via `sanitizeErrorDetail` to redact tokens/passwords/credentials), an understated `详情 / Details` toggle expands a scrollable monospace block with error code and one-click copy. Expanding a toast pauses its auto-dismiss timer until collapsed.
- `frontend/src/lib/error-toast.ts` (`notifyAppError`) renders error toasts with progressive raw-error disclosure and one-click `Toast.Action` buttons whenever `fix` is present (for example, `switch_free_port` → 「换个可用端口」, calling `api.switchToAvailablePort()` and invalidating status/home/service queries). Header and Connect-page stopped error states surface the same one-click action.
- `frontend/src/providers.tsx` registers a global `MutationCache.onError` alongside `QueryCache.onError` so mutations automatically display actionable error toasts without boilerplate `onError` handlers. Dialog forms that render inline validation errors opt out of duplicate toasts with `meta: { suppressErrorToast: true }`.
- `frontend/src/components/error-boundary.tsx` provides `AppErrorBoundary` (wrapping the React tree in `main.tsx`) and `RouteErrorFallback` (attached as root `errorElement` in `router.tsx`) so unexpected UI exceptions render a recoverable fallback view with 「重新加载」 and 「返回接入」 actions.
- **Automated guardrails**:
  - Go AST tests (`internal/desktop/errors_guard_test.go`, `errors_guard_test.go`) parse all non-test `.go` files and fail if any `errors.New` or `fmt.Errorf` contains a Chinese rune (`unicode.Han`), blocking regressions back to untyped string errors.
  - Frontend localization tests (`frontend/src/lib/errors.test.ts`) verify the shared rule table matches the generated `ErrorCode` enum 1:1 and test every code and parameter variant in both `zh-CN` and `en`, asserting zero Chinese characters and zero uninterpolated placeholders in English output.

## Alternatives considered

- **Wrap every Wails binding in a `{ data, error }` envelope**: would break idiomatic Go error returns and complicate all bound methods. Wails v3 supports `ServiceOptions.MarshalError` natively.
- **Keep regex string matching on the frontend only**: brittle across Go/OS locales and cannot reliably attach structured parameters (such as port number) or safe remediation intents.

## Failure bounds

- Unrecognized errors fall back to `code: "UNKNOWN"` and preserve localized fallback text via `localizeErrorMessage`, never crashing the parser.
- Clicking a toast fix action catches and reports any secondary failure through `notifyAppError` instead of leaving an unhandled rejection.
- `SwitchToAvailablePort()` never mutates `config.yaml` unless a free port is successfully probed and validated, and never interferes with `AKPROXY_PORT` env override semantics when starting.
