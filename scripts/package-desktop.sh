#!/bin/bash
# Keep the update a single Wails target. Test both the installation and
# the update from isolated directories, without development/test overrides.
set -euo pipefail
cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
unset AK_TEST_ENGINE SCARF_TEST_LIB
bin=build/bin
platform=$(go env GOOS)
ext=$(go env GOEXE)
if [[ "$platform" != darwin ]]; then
  [[ "$(go env GOARCH)" == amd64 ]]
  VERSION=$("$bin/akproxy-cli$ext" --version | tr -d '\r')
  [[ "$VERSION" =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-rc\.[1-9][0-9]*)?$ ]] || exit 1
  export VERSION
fi
case "$platform" in
  darwin)
    app=akproxy.app
    zip=$bin/akproxy-darwin-universal.zip
    # No __MACOSX resource-fork entries: Wails expects one root .app.
    ditto -c -k --norsrc --keepParent "$bin/$app" "$zip"
    ditto -x -k "$zip" "$work/update"
    [[ $(ls -A "$work/update") == "$app" ]]
    hdiutil attach -readonly -nobrowse -mountpoint "$work/volume" "$bin/akproxy.dmg"
    trap 'hdiutil detach "$work/volume" && rm -rf "$work"' EXIT
    ditto "$work/volume/$app" "$work/full/$app"
    hdiutil detach "$work/volume"
    trap 'rm -rf "$work"' EXIT
    for dir in "$work/full" "$work/update"; do
      codesign --verify --deep --strict --all-architectures "$dir/$app"
      cmp "$bin/$app/Contents/Frameworks/libakplugins.dylib" "$dir/$app/Contents/Frameworks/libakplugins.dylib"
      "$dir/$app/Contents/MacOS/akproxy" --check-plugin-engine
      echo "${dir##*/}: verified app signature, matching dylib and JS execution"
    done
    exit 0
    ;;
  windows)
    export AK_PACKAGE_WORK
    AK_PACKAGE_WORK=$(cygpath -w "$work")
    # shellcheck disable=SC2016 # PowerShell expands its own variables.
    pwsh -NoProfile -Command '
      $ErrorActionPreference = "Stop"
      Compress-Archive -Force -Path build/bin/akproxy.exe -DestinationPath build/bin/akproxy-windows-amd64.zip
      Expand-Archive -Path build/bin/akproxy-windows-amd64.zip -DestinationPath "$env:AK_PACKAGE_WORK/update"'
    wails3 generate webview2bootstrapper -dir "$bin"
    makensis -V3 -DWAILS_INSTALL_SCOPE=user -DINFO_PRODUCTVERSION="$VERSION" \
      -DNUMERIC_VERSION="${VERSION%-rc.*}.0" -DARG_WAILS_AMD64_BINARY="$(cygpath -aw "$bin/akproxy.exe")" \
      build/windows/installer/project.nsi
    test -s "$bin/akproxy-windows-amd64-setup.exe"
    copies=("$work/update")
    lib=engine/target/x86_64-pc-windows-msvc/release/akplugins.dll
    ;;
  linux)
    mkdir "$work/update" "$work/full"
    archive=$bin/akproxy-linux-amd64
    tar -czf "$archive.tar.gz" -C "$bin" akproxy
    tar -czf "$archive-full.tar.gz" -C "$bin" akproxy akproxy-cli
    tar -xzf "$archive.tar.gz" -C "$work/update"
    tar -xzf "$archive-full.tar.gz" -C "$work/full"
    wails3 generate .desktop -name akproxy -exec /usr/lib/akproxy/akproxy -icon akproxy \
      -categories 'Development;' -keywords 'AI;Proxy;' -outputfile "$bin/akproxy.desktop"
    chmod 644 "$bin/akproxy.desktop"
    desktop-file-validate "$bin/akproxy.desktop"
    wails3 generate icons -input build/appicon.png -linuxoutputdir "$bin/icons" -linuxsizes 256 \
      -macfilename "" -windowsfilename ""
    wails3 tool package -name akproxy-linux-amd64 -format deb -config build/linux/nfpm.yaml -out "$bin"
    [[ $(dpkg-deb -f "$archive.deb" Version) == "${VERSION/-rc./~rc.}" ]]
    dpkg-deb -x "$archive.deb" "$work/deb"
    cmp "$bin/akproxy-cli" "$work/deb/usr/bin/akproxy"
    cmp "$bin/akproxy-cli" "$work/full/akproxy-cli"
    copies=("$work/full" "$work/update" "$work/deb/usr/lib/akproxy")
    lib=engine/target/x86_64-unknown-linux-gnu/release/libakplugins.so
    ;;
  *) exit 1 ;;
esac

check_copy() {
  local expected
  expected=$(sha256sum < "$1")
  [[ $(sha256sum < "$2") == "$expected" ]]
}

[[ $(ls -A "$work/update") == "akproxy$ext" ]]
digest=$(sha256sum "$lib" | cut -d' ' -f1)
for dir in "${copies[@]}"; do
  check_copy "$bin/akproxy$ext" "$dir/akproxy$ext"
  # A stale library from a previous manual installation must be ignored.
  echo stale > "$dir/${lib##*/}"
  if [[ "$ext" == .exe ]]; then
    LOCALAPPDATA=$(cygpath -w "$dir/cache")
    export LOCALAPPDATA
  else
    export XDG_CACHE_HOME="$dir/cache"
  fi
  cached="$dir/cache/akproxy-engines/$digest/${lib##*/}"
  SCARF_AKPLUGINS_LIB=missing "$dir/akproxy$ext" --check-plugin-engine
  check_copy "$lib" "$cached"
  echo corrupt > "$cached"
  "$dir/akproxy$ext" --check-plugin-engine
  check_copy "$lib" "$cached"
  echo "${dir##*/}: verified JS execution and cache repair for $digest"
done
