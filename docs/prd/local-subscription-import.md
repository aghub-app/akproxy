# Local Subscription Import (Magpie)

## Problem

Users who already maintain OAuth subscription logins locally in Magpie (`~/.config/magpie/logins.json` and `~/.config/magpie/plugin-auth.json`) have to repeat browser OAuth flows one by one when onboarding to akproxy.

## Users

Desktop akproxy users migrating or sharing existing local Magpie OAuth subscriptions (Codex, Grok) into akproxy without re-authenticating in a browser.

## Goals

- Provide a one-click scan and selective import flow from the Subscriptions page (both empty state and populated toolbar).
- Support converting Magpie's Codex (`agent: "codex"` with inline `auth.tokens`) and Grok (`agent: "plugin:grok"` backed by `plugin-auth.json`) OAuth credentials into valid CLIProxyAPI `auths/` files without losing token refresh compatibility.
- Keep all OAuth tokens and secrets strictly in the Go backend; the renderer only sees safe, secret-free candidate DTOs.
- Respect Livestream mode masking on candidate labels inside the import dialog.
- Never overwrite existing accounts for the same identity, never modify `config.yaml` or `sources.json`, and immediately refresh runtime accounts when the embedded proxy is running.

## Non-goals

- Importing non-akproxy Magpie plugins (e.g., Raccoon, Rainyun, Trae, WorkBuddy).
- Importing incomplete credentials missing a refresh token or carrying an untrusted issuer.
- Writing back to or modifying Magpie's files under `~/.config/magpie/`.
- Automatically importing accounts without explicit user selection and confirmation.

## Flows

1. User clicks **导入本地订阅** (**Import local subscriptions**) on `/subscriptions`.
2. Dialog opens and immediately invokes `ScanLocalSubscriptions`.
3. Backend reads `~/.config/magpie/logins.json` (and `plugin-auth.json` if present), extracts supported OAuth entries, checks existing `auths/` records for duplicates, caches converted payloads in backend memory keyed by deterministic candidate IDs, and returns safe DTOs.
4. UI displays:
   - Missing file state if `logins.json` does not exist.
   - Empty state if no supported OAuth entries are found.
   - Selectable list of candidates (all non-duplicate candidates pre-selected; already-added candidates disabled and marked **已导入** / **Already added**).
5. User toggles desired accounts and clicks **导入所选** (**Import selected**).
6. Backend re-checks duplicates, writes each selected account exclusively (`O_CREATE|O_EXCL`, mode `0600`) to `auths/`, reloads `coreAuth` if running, and returns imported/skipped counts.
7. Frontend invalidates account, home, model, and usage queries and shows a summary toast.

## Failure behavior

- Missing `~/.config/magpie/logins.json` is not an error; it returns `found: false` with an empty list.
- Unreadable or malformed `logins.json` surfaces a localized error with a retry action.
- Stale or unknown candidate IDs on import return a clear error prompting a rescan.
- Existing files on disk are never overwritten; duplicate identities are skipped cleanly.

## Acceptance criteria

- Serialized `ScanLocalSubscriptions` responses never contain `access_token`, `refresh_token`, or `id_token`.
- Imported Codex and Grok files are recognized by `SubscriptionAccounts()` and CLIProxyAPI's `FileTokenStore`.
- Importing never modifies `config.yaml`, `sources.json`, or existing auth files for the same account identity.
- Both `zh-CN` and `en` UI copy are complete and consistent with akproxy's Taste rules.
