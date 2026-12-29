# ADR: Local Magpie Subscription Scan and Selective Import

## Context

akproxy stores OAuth subscription credentials as individual JSON files under its app-owned `auths/` directory managed by CLIProxyAPI v8's `FileTokenStore`. Users with local Magpie installations already store OAuth logins in `~/.config/magpie/logins.json` (inline `auth.tokens` for Codex) and `~/.config/magpie/plugin-auth.json` (plugin-keyed OAuth records for `plugin:grok`, whose JWT `iss` is `https://auth.x.ai` and `aud` matches CLIProxyAPI's public xAI client ID).

## Decision

1. **Backend-only secret staging**: `Runtime.ScanLocalSubscriptions()` reads Magpie's files, converts supported entries into CLIProxyAPI-compatible payload maps, and caches them in memory (`Runtime.importCache` guarded by `Runtime.importMu`) keyed by a deterministic 16-hex SHA-256 candidate ID derived from `(source, serviceID, identityKey)`. Only secret-free `LocalSubscriptionCandidate` DTOs cross the Wails boundary.
2. **Provider scope**: Only providers whose Magpie OAuth tokens are directly compatible with CLIProxyAPI v8 refresh flows are imported:
   - **Codex** (`agent == "codex"`): requires `access_token` and `refresh_token`; derives `email`, `account_id`, `plan_type`, and `expired` from JWT claims / entry fields and writes a `type: "codex"` JSON file matching `CodexTokenStorage`.
   - **Grok / xAI** (`agent == "plugin:grok" | "grok" | "xai"`): resolves `entry.Home` in `plugin-auth.json`, requires `type == "oauth"` with `access` and `refresh`, validates any JWT `iss` against `x.ai`, and writes a `type: "xai"`, `auth_kind: "oauth"` JSON file matching `xai.TokenStorage` (omitting `token_endpoint` so CLIProxyAPI's `XAIAuth.RefreshTokens` performs standard OIDC discovery).
3. **Non-overwriting exclusive writes & runtime reload**: `Runtime.ImportLocalSubscriptions(ids)` re-checks existing `auths/` records right before writing, skips matching identities (`account_id`/`email` for Codex, `sub`/`email` for xAI), writes new files via `O_WRONLY|O_CREATE|O_EXCL` (`0600`) with suffix disambiguation on filename collision, never touches `config.yaml` or `sources.json`, and calls `coreAuth.Load(ctx)` when the embedded proxy is running.

## Alternatives considered

- **Sending tokens to the renderer and posting them back on import**: Rejected because it violates akproxy's invariant that plaintext credentials never cross into the frontend.
- **Importing all Magpie plugins generically**: Rejected because third-party Magpie plugins (Raccoon, Rainyun, Trae, WorkBuddy) are not akproxy subscription providers and lack CLIProxyAPI executors.
- **Overwriting existing accounts on re-import**: Rejected to avoid clobbering newer rotated refresh tokens already managed by akproxy.

## Consequences & failure bounds

- In-memory staging cache is process-local and cleared/replaced on each scan; if the app restarts between scan and import, the user simply rescans.
- Tests inject a synthetic temp directory via `Runtime.magpieDir`, ensuring unit tests never read real user credentials.
