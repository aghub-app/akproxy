<p align="center">
  <img src="build/icon-round.png" width="128" height="128" alt="akproxy icon">
</p>

<h1 align="center">akproxy</h1>

<p align="center">
  <strong>Stop paying twice for AI.</strong><br>
  Turn the AI subscriptions and API keys you already pay for into one local proxy for Claude Code, Codex, OpenCode, Pi, and any OpenAI- or Anthropic-compatible tool.
</p>

<p align="center">
  <a href="https://github.com/aghub-app/akproxy/releases">Download</a> · <a href="#quick-start">Quick start</a> · <a href="#docker-and-server-experimental">Docker (Experimental)</a> · <a href="#development">Development</a> · <a href="README.md">中文</a>
</p>

<p align="center">
  <a href="https://github.com/aghub-app/akproxy/releases"><img src="https://img.shields.io/github/v/release/aghub-app/akproxy" alt="Latest release"></a>
  <a href="https://github.com/aghub-app/akproxy/actions/workflows/macos-dmg.yml"><img src="https://img.shields.io/github/actions/workflow/status/aghub-app/akproxy/macos-dmg.yml?label=release" alt="Release build status"></a>
  <a href="https://github.com/aghub-app/akproxy/releases"><img src="https://img.shields.io/github/downloads/aghub-app/akproxy/total" alt="Downloads"></a>
  <a href="https://github.com/aghub-app/akproxy/stargazers"><img src="https://img.shields.io/github/stars/aghub-app/akproxy" alt="GitHub Stars"></a>
</p>

akproxy is a desktop app for macOS, Windows, and Linux built on [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI). No hand-edited proxy YAML, and your existing tool configs stay untouched:

- **10 subscriptions + third-party API sources**: Codex, Claude, Gemini, Grok, Kimi (`kimi.com` and `kimi.ai`), Devin, Meta, GitHub Copilot, OpenCode Go, and Command Code Goat, plus `models.dev` provider templates and custom OpenAI / Anthropic endpoints. Sign in to multiple accounts per service with round-robin routing and live quota tracking in the app and menu bar.
- **Launch tools directly from your terminal**: Run `akproxy claude`, `akproxy codex`, `akproxy opencode`, or `akproxy pi` without modifying your existing setup. Use `akproxy model` to pick a default model and `akproxy usage` to check quotas.
- **Standard local endpoints**: Listens on `http://127.0.0.1:8317/v1` by default, speaks both OpenAI and Anthropic formats, and keeps running in the system tray when you close the window.

## Quick start

1. Grab the installer for your OS from [**Releases**](https://github.com/aghub-app/akproxy/releases) (macOS universal, Windows / Linux amd64). On macOS, drag `akproxy.app` into Applications.
2. Add an account under **Subscriptions** or **API Sources**.
3. Open **Connect** and copy a terminal launch command, or copy the local base URL and client key into your tool.

### Installing and updating on Windows and Linux

Verify your download against `SHA256SUMS` on the same [release](https://github.com/aghub-app/akproxy/releases). Older releases still use the `-full` archives. The Windows ZIP and Linux tar.gz without `-full` are reserved for in-app updates.

- **Windows 10+ x64** — Run `akproxy-windows-amd64-setup.exe` and open akproxy from Start. The installer has no Authenticode signature, so Windows may show an unknown publisher. Setup needs internet access if WebView2 is missing. Quit from the tray before running a newer installer or uninstalling from Installed apps. In-app updates replace the desktop and plugin engine only. Run Setup to update the CLI too. Installing the user command requires named streams (for example, on NTFS). If an unmanaged command is in the way, inspect and move it before restarting the app. You can also run `akproxy-cli.exe` in the installation folder directly.
- **Ubuntu 24.04 / Debian 13 amd64** — Run `sudo apt install ./akproxy-linux-amd64.deb` in your download directory and launch from the applications menu. Quit and repeat with the new package to upgrade. Use `sudo apt remove akproxy` to uninstall. The CLI lives at `/usr/bin/akproxy`. Check `type -a akproxy` for an older user command that might take precedence. Tray visibility requires a StatusNotifier host.
- **Other Linux amd64 systems** — Extract `akproxy-linux-amd64-full.tar.gz` into a writable folder, keep both files together and run `./akproxy`. This requires compatible glibc, GTK 4, WebKitGTK 6.0, D-Bus and a working WebKit sandbox. Replace both files to update the CLI.

## Docker and Server (Experimental)

> [!WARNING]
> **Experimental. Use it at your own risk.**
>
> Server / Docker mode is still early, and its security boundaries and remote sign-in flows are still evolving. **Do not expose the management or proxy ports directly to the public internet.** If you need remote access, put full-site authentication and HTTPS in front of it with a reverse proxy (Nginx, Caddy, Cloudflare Access, etc.), or tunnel over SSH / a private network.

Prebuilt multi-arch images (`linux/amd64`, `linux/arm64`) are published to `ghcr.io/aghub-app/akproxy` on every public release (`latest` for stable, `AKPROXY_IMAGE_TAG=rc` for release candidates).

```sh
export AKPROXY_WEB_TOKEN="$(openssl rand -hex 32)"
docker compose pull && docker compose up -d
```

- The management UI listens on `http://127.0.0.1:8080` (any username, `AKPROXY_WEB_TOKEN` as password) and the proxy on `http://127.0.0.1:8317/v1`.
- If you serve the proxy behind HTTPS, a custom port, or a path prefix, set `AKPROXY_PUBLIC_URL` (for example `https://api.example.org/relay`) so Connect examples and the OpenAPI spec match your public URL.
- For environment variables, reverse-proxy setup, and security details, see [docs/adr/wails-server-mode.md](docs/adr/wails-server-mode.md).

## Development

Requires Go 1.27.5, Node.js, pnpm, and the Wails `v3.2.0` CLI:

```sh
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.2.0
wails3 task dev      # run in dev mode
wails3 task build    # build desktop app
go test ./...        # run tests
```

Release packaging is documented in [docs/releasing.md](docs/releasing.md), and the product spec lives in [docs/spec.md](docs/spec.md).

## Credits & License

Sign-in, request forwarding, and multi-account routing are powered by [CLIProxyAPI](https://github.com/router-for-me/CLIProxyAPI).

MIT License · Bugs and feedback: [GitHub Issues](https://github.com/aghub-app/akproxy/issues).
