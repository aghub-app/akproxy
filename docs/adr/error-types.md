# ADR: Structured Application Errors & Actionable Frontend Recovery

## Context

Previously, Go desktop methods returned plain `error` strings (often wrapping raw OS errors such as `bind: address already in use` or `net/http` failures). The frontend rendered raw strings via `errorText()` and scattered per-mutation `onError` toast callbacks across components. This created three problems:

1. Low-level Go / OS error strings leaked directly to users without human-readable guidance.
2. Recoverable failures (most notably `PORT_IN_USE`) could not offer one-click remediation directly inside the error toast or status banner.
3. Unhandled React render or router errors had no `ErrorBoundary` fallback, risking a blank desktop window.

## Decision

### 1. Typed `AppError` and standard `ErrorCode` in Go

Define `ErrorCode`, `FixAction`, and `AppError` in `internal/desktop/errors.go`:

- `AppError` carries:
  - `code`: stable machine-readable enum (`PORT_IN_USE`, `NO_CLIENT_KEYS`, `INVALID_PORT`, `INVALID_LISTEN_HOST`, `INVALID_PROXY_URL`, `REGION_BLOCKED`, `GITHUB_RATE_LIMIT`, `INVALID_BASE_URL`, `EMPTY_API_KEY`, `AUTH_INVALID`, `UPSTREAM_UNREACHABLE`, `UPSTREAM_TIMEOUT`, `TLS_ERROR`, `NO_MODELS_DETECTED`, `DUPLICATE_SOURCE`, `SERVICE_NOT_RUNNING`, `SERVICE_ALREADY_RUNNING`, `SERVICE_START_TIMEOUT`, `LOGIN_IN_PROGRESS`, `LOGIN_CANCELLED`, `NOT_FOUND`, `CONFIG_READ_FAILED`, `CONFIG_WRITE_FAILED`, `CLI_INSTALL_FAILED`, `UNKNOWN`).
  - `message`: concise fallback message.
  - `detail`: optional diagnostic text for debugging.
  - `params`: optional key-value map (e.g., `{ "port": "8317" }`).
  - `fix`: optional actionable remediation identifier (`switch_free_port`, `open_settings_service`, `open_settings_keys`, `start_service`).
- `ClassifyError(err)` maps already-typed `*AppError` values as well as standard OS/network/domain errors (`syscall.EADDRINUSE`, `context.DeadlineExceeded`, TLS/DNS/connection errors, known domain sentinels) into a structured `*AppError`.
- `REGION_BLOCKED` takes precedence over generic authorization errors for a region-denied token exchange. It and `INVALID_PROXY_URL` link to service settings and omit raw provider responses or proxy credentials.
- `GITHUB_RATE_LIMIT` takes precedence over generic HTTP 403 authorization errors for GitHub API rate-limit responses (HTTP 403 with `X-RateLimit-Remaining: 0` or rate-limit body, and HTTP 429). It carries optional `params.resetAt` and `fix: open_settings_service`, and `UpdatePrefsStatus.lastError` exposes structured update failures to the update card.
- `Status` includes `errorDetail *AppError` alongside `error string` so asynchronous startup or runtime failures retain their code, parameters, and fix action across `Status()` polling and `server:status` events.
- `Runtime.SwitchToAvailablePort()` (exposed via `App.SwitchToAvailablePort()`) finds an open TCP port on the configured listen host, persists it into `config.yaml`, and starts the proxy.

### 2. Native Wails v3 error marshaling

Configure `application.Options.MarshalError = desktop.MarshalAppError` in `main.go`. Wails v3 automatically serializes every Go error returned by any bound method into JSON attached to `RuntimeError.cause` in the frontend without changing method signatures.

### 3. Unified frontend translation, actionable toasts, and error boundaries

- `frontend/src/lib/errors.ts` parses structured `AppError` payloads (from Wails `RuntimeError.cause`, `Status.errorDetail`, or JSON strings) and maps each `ErrorCode` to calm, human-readable Simplified Chinese and English copy via `formatAppError(error, locale)`.
- `frontend/src/lib/error-toast.ts` (`notifyAppError`) renders error toasts with one-click `Toast.Action` buttons whenever `fix` is present (for example, `switch_free_port` → 「换个可用端口」, calling `api.switchToAvailablePort()` and invalidating status/home/service queries). Header and Connect-page stopped error states surface the same one-click action.
- `frontend/src/providers.tsx` registers a global `MutationCache.onError` alongside `QueryCache.onError` so mutations automatically display actionable error toasts without boilerplate `onError` handlers. Dialog forms that render inline validation errors opt out of duplicate toasts with `meta: { suppressErrorToast: true }`.
- `frontend/src/components/error-boundary.tsx` provides `AppErrorBoundary` (wrapping the React tree in `main.tsx`) and `RouteErrorFallback` (attached as root `errorElement` in `router.tsx`) so unexpected UI exceptions render a recoverable fallback view with 「重新加载」 and 「返回接入」 actions.

## Alternatives considered

- **Wrap every Wails binding in a `{ data, error }` envelope**: would break idiomatic Go error returns and bloat all 39 bound methods. Wails v3 already supports `Options.MarshalError` natively.
- **Keep regex string matching on the frontend only**: brittle across Go/OS locales and cannot reliably attach structured parameters (such as port number) or safe remediation intents.

## Failure bounds

- Unrecognized errors fall back to `code: "UNKNOWN"` and preserve localized fallback text via `localizeErrorMessage`, never crashing the parser.
- Clicking a toast fix action catches and reports any secondary failure through `notifyAppError` instead of leaving an unhandled rejection.
- `SwitchToAvailablePort()` never mutates `config.yaml` unless a free port is successfully probed and validated, and never interferes with `AKPROXY_PORT` env override semantics when starting.
