# ADR: Multi-Source Local OAuth Subscription Scan and Two-Step Import

## Context

akproxy stores OAuth subscription credentials as individual JSON files under its app-owned `auths/` directory managed by CLIProxyAPI v8's `FileTokenStore`. Developers frequently already hold valid OAuth subscription sessions locally across multiple tools (Magpie, CC-Switch, Codex CLI, Claude Code, OpenCode). Re-running browser OAuth flows for each account is repetitive, while showing hardcoded tool names for tools not installed on the user's machine creates clutter.

## Decision

1. **Pluggable multi-source scanners with detected-only `Origins`**:
   - `Runtime.ScanLocalSubscriptions()` scans supported local tool paths, converts compatible entries into CLIProxyAPI-compatible payload maps, and stages them in process-local memory (`Runtime.importCache` guarded by `Runtime.importMu`) keyed by a deterministic 16-hex SHA-256 candidate ID derived from `(source, serviceID, identityKey)`.
   - `LocalSubscriptionScanResult` returns `Origins []LocalImportOrigin` (`id`, `label`, `count`, `importableCount`) containing **only** tools actually detected on the machine with `>= 1` valid candidate, alongside secret-free `LocalSubscriptionCandidate` DTOs and localized `Warnings`.
   - The renderer implements a generic two-step dialog: Step 1 lists only detected `origins` (or a generic empty state mentioning no specific tools when none are detected); Step 2 lists the chosen source's accounts with search (when >6 items), select-all, Livestream masking, and `alreadyAdded` status. Hidden in Server/Docker mode.
2. **Compatible provider & tool matrix**:
   - **Magpie** (`~/.config/magpie/logins.json` + `plugin-auth.json`): Codex (`type: "codex"`), Grok (`type: "xai"`, `auth_kind: "oauth"`).
   - **CC-Switch** (`$CC_SWITCH_CONFIG_DIR` / `~/.cc-switch/`): `codex_oauth_auth.json` -> Codex; `xai_oauth_auth.json` (skipping `requires_reauth: true`) -> Grok; `copilot_auth.json` (v3 & v1 fallback, `github.com` only) -> Copilot (`type: "copilot"`, `auth_kind: "oauth"`).
   - **Codex CLI** (`$CODEX_HOME` / `~/.codex/auth.json`): Codex (`tokens` object).
   - **Claude Code** (`$CLAUDE_CONFIG_DIR` / `~/.claude/.credentials.json`): Claude (`claudeAiOauth` -> `type: "claude"`).
   - **OpenCode** (`$XDG_DATA_HOME` / `~/.local/share/opencode/auth.json`): OAuth entries cleanly mapping to Codex, Claude, Grok, or Copilot.
   - **Gemini CLI (`~/.gemini/oauth_creds.json`) is intentionally excluded**: `CLIProxyAPI/v8/sdk/auth/filestore.go` ignores `type: "gemini"`, and akproxy's `gemini` service uses `type: "antigravity"` whose OAuth client is incompatible with Gemini CLI refresh tokens.
3. **Non-overwriting exclusive writes & runtime reload**:
   - `Runtime.ImportLocalSubscriptions(ids)` re-checks existing `auths/` records right before writing, skips matching identities, writes new files via `O_WRONLY|O_CREATE|O_EXCL` (`0600`) with suffix disambiguation on filename collision, never touches `config.yaml` or `sources.json`, and calls `coreAuth.Load(ctx)` when the embedded proxy is running.

## Alternatives considered

- **Sending tokens to the renderer and posting them back on import**: Rejected because plaintext credentials must never cross into the frontend.
- **Importing `~/.gemini/oauth_creds.json` into `antigravity`**: Rejected because token refresh would fail due to OAuth client mismatch and `CLIProxyAPI/v8` ignores `type: "gemini"`.
- **Overwriting existing accounts on re-import**: Rejected to avoid clobbering newer rotated refresh tokens already managed by akproxy.

## Consequences & failure bounds

- In-memory staging cache is process-local and cleared/replaced on each scan; if the app restarts between scan and import, the user simply rescans.
- Unit tests inject synthetic temp directories via `Runtime.localSubImportLocs`, ensuring tests never touch real user credentials.
