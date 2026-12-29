# Local Subscription Import

## Problem

Users who already maintain OAuth subscription logins locally in desktop tools or coding CLIs (Magpie, CC-Switch, Codex CLI, Claude Code, OpenCode) have to repeat browser OAuth flows one by one when onboarding to akproxy.

## Users

Desktop akproxy users migrating or sharing existing local OAuth subscriptions (Codex, Grok, Claude, GitHub Copilot) into akproxy without re-authenticating in a browser. Hidden in Server/Docker mode.

## Goals

- Provide a generic two-step scan and selective import flow from the Subscriptions page (both empty state and populated toolbar, desktop mode only).
- Auto-detect installed local tools on the user's machine and display **only** tools actually present with at least one valid importable subscription candidate — never display or mention undetected tools in the UI or empty state.
- Support converting compatible local OAuth credentials into valid CLIProxyAPI `auths/` files without losing token refresh compatibility:
  - **Magpie** (`~/.config/magpie/logins.json` + `plugin-auth.json`): Codex, Grok (`xai`)
  - **CC-Switch** (`$CC_SWITCH_CONFIG_DIR` / `~/.cc-switch/codex_oauth_auth.json`, `xai_oauth_auth.json`, `copilot_auth.json`): Codex, Grok (`xai`), GitHub Copilot (`github.com` only)
  - **Codex CLI** (`$CODEX_HOME` / `~/.codex/auth.json`): Codex
  - **Claude Code** (`$CLAUDE_CONFIG_DIR` / `~/.claude/.credentials.json`): Claude
  - **OpenCode** (`$XDG_DATA_HOME` / `~/.local/share/opencode/auth.json`): Codex, Claude, Grok (`xai`), GitHub Copilot
- Keep all OAuth tokens and secrets strictly in the Go backend; the renderer only sees safe, secret-free candidate and origin DTOs.
- Respect Livestream mode masking on candidate labels inside the import dialog.
- Never overwrite existing accounts for the same identity, never modify `config.yaml` or `sources.json`, and immediately refresh runtime accounts when the embedded proxy is running.

## Non-goals

- Importing Gemini CLI (`~/.gemini/oauth_creds.json`), as CLIProxyAPI v8 ignores `type: "gemini"` and Antigravity's OAuth client is incompatible with Gemini CLI refresh tokens.
- Importing non-akproxy Magpie plugins (e.g., Raccoon, Rainyun, Trae, WorkBuddy) or CC-Switch GitHub Enterprise Copilot accounts.
- Importing incomplete credentials missing a refresh token, flagged `requires_reauth`, or carrying an untrusted issuer.
- Writing back to or modifying any external tool's files on disk.
- Automatically importing accounts without explicit user selection and confirmation.

## Flows

1. User clicks **导入本地订阅** (**Import local subscriptions**) on `/subscriptions` (desktop mode only).
2. Dialog opens and immediately invokes `ScanLocalSubscriptions`.
3. Backend scans all supported local tool locations, extracts compatible OAuth entries, checks existing `auths/` records for duplicates, caches converted payloads in backend memory keyed by deterministic candidate IDs, and returns `origins` (only tools with `>= 1` valid candidate), secret-free `candidates`, and any localized `warnings`.
4. **Step 1 (Choose detected local source)**:
   - If `origins` is empty, displays a generic empty state (**未检测到可导入的本地工具配置** / **No importable local tool configs found**) with a **重新扫描** (**Rescan**) button — never naming undetected tools.
   - Otherwise lists each detected local tool with its discovered and importable counts.
5. **Step 2 (Select & import accounts from the chosen source)**:
   - Clicking a detected source enters Step 2 with a Back button, source name, search input (shown when the source has >6 accounts), select-all/deselect-all toggle, and checkbox list (non-duplicate accounts pre-selected; already-added accounts disabled and marked **已添加** / **Added**; labels masked in Livestream mode).
6. User toggles desired accounts and clicks **导入所选（{count}）** (**Import selected ({count})**).
7. Backend re-checks duplicates, writes each selected account exclusively (`O_CREATE|O_EXCL`, mode `0600`) to `auths/`, reloads `coreAuth` if running, and returns imported/skipped counts.
8. Frontend invalidates account, home, model, and usage queries and shows a summary toast.

## Failure behavior

- Missing tool directories or files are not errors; those tools are simply omitted from `origins`.
- Unreadable or malformed files from an installed tool surface a localized warning without blocking other detected tools.
- Stale or unknown candidate IDs on import return a clear localized error prompting a rescan.
- Existing files on disk are never overwritten; duplicate identities are skipped cleanly.

## Acceptance criteria

- Serialized `ScanLocalSubscriptions` responses never contain `access_token`, `refresh_token`, or `id_token`.
- `origins` only includes tools actually detected on the machine with `>= 1` valid candidate; the empty state never mentions specific undetected tool names.
- Imported Codex, Grok, Claude, and GitHub Copilot files are recognized by `SubscriptionAccounts()` and CLIProxyAPI's `FileTokenStore`.
- Importing never modifies `config.yaml`, `sources.json`, or existing auth files for the same account identity.
- Local subscription import is hidden in Server/Docker mode (`isServer`).
- Both `zh-CN` and `en` UI copy are complete and consistent with akproxy's Taste rules.
