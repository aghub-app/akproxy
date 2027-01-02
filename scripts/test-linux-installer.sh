#!/bin/bash
# Install only on an ephemeral GitHub-hosted VM. Run both GUI versions as its ordinary user.
set -euo pipefail
[[ ${GITHUB_ACTIONS:-} == true && ${AK_INSTALL_TEST:-} == github-hosted && $EUID != 0 ]]
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
export HOME="$root/home" AKPROXY_CONFIG_DIR="$root/config" AKPROXY_PORT=18317
mkdir -p "$HOME"
app=/usr/lib/akproxy/akproxy
entry=/usr/share/applications/akproxy.desktop
icon=/usr/share/icons/hicolor/256x256/apps/akproxy.png
cli=/usr/bin/akproxy
[[ ! -e "$app" && ! -e "$cli" ]]
dpkg --compare-versions '1.0.5~rc.1' lt '1.0.5~rc.10'
dpkg --compare-versions '1.0.5~rc.10' lt '1.0.5'
for version in 1.0.5-rc.1 1.0.5; do
  folder=build/rc
  if [[ "$version" == 1.0.5 ]]; then folder=build/bin; fi
  deb="./$folder/akproxy-linux-amd64.deb"
  sudo apt-get install -y "$deb"
  [[ $(dpkg-query -W -f='${Version}' akproxy) == "${version/-rc./~rc.}" ]]
  [[ -x "$app" && ! -w "$app" && -x "$cli" && -s "$icon" ]]
  desktop-file-validate "$entry"
  grep -Fx "Exec=$app" "$entry"
  grep -Fx 'Icon=akproxy' "$entry"
  [[ $("$cli" --version) == "$version" ]]
  "$app" --check-plugin-engine
  # Use a real D-Bus session and display. Check a mapped window as well as
  # the host IPC, which can come up before WebKit has created the window.
  dbus-run-session -- xvfb-run -a bash -seuo pipefail -- "$app" "$cli" "$version" <<'GUI'
    "$1" >"$HOME/desktop.log" 2>&1 &
    pid=$!
    trap 'kill "$pid" 2>/dev/null || true; wait "$pid" || true' EXIT
    if ! timeout 60 xdotool search --sync --onlyvisible --pid "$pid" --name akproxy; then
      cat "$HOME/desktop.log" >&2
      exit 1
    fi
    [[ $(readlink "/proc/$pid/exe") == "$1" ]]
    "$2" status --json | jq -e --arg version "$3" '.version == $version and .mode == "desktop"'
    [[ -S "$AKPROXY_CONFIG_DIR/control.sock" && $(stat -c %a "$AKPROXY_CONFIG_DIR/control.sock") == 600 ]]
    echo "$3 verified non-root window, IPC, system CLI and plugin engine"
GUI
  [[ ! -e "$HOME/.local/bin/akproxy" && ! -e "$HOME/.akproxy-cli-path.lock" ]]
  if [[ "$version" == *-rc.* ]]; then
    mkdir -p "$AKPROXY_CONFIG_DIR"/{auths,plugins}
    echo keep > "$AKPROXY_CONFIG_DIR/auths/test.txt"
    echo keep > "$AKPROXY_CONFIG_DIR/plugins/test.txt"
    sha256sum "$AKPROXY_CONFIG_DIR"/{config.yaml,auths/test.txt,plugins/test.txt} > "$root/preserved"
  fi
done
cmp "$app" build/bin/akproxy
cmp "$cli" build/bin/akproxy-cli
sudo apt-get purge -y akproxy
for path in "$app" "$cli" "$entry" "$icon"; do [[ ! -e "$path" ]]; done
sha256sum -c "$root/preserved"
echo "RC to stable upgrade, permissions, purge and user data preservation passed"
