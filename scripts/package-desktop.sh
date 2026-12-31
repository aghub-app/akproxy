#!/bin/bash
# Keep the update a single Wails target. Test both the installation and
# the update from isolated directories, without development/test overrides.
set -euo pipefail
cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
unset AK_TEST_ENGINE SCARF_TEST_LIB
bin=build/bin
case "$(go env GOOS)" in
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
      Compress-Archive -Force -Path build/bin/akproxy.exe,build/bin/akproxy-cli.exe -DestinationPath build/bin/akproxy-windows-amd64-full.zip
      Expand-Archive -Path build/bin/akproxy-windows-amd64.zip -DestinationPath "$env:AK_PACKAGE_WORK/update"
      Expand-Archive -Path build/bin/akproxy-windows-amd64-full.zip -DestinationPath "$env:AK_PACKAGE_WORK/full"'
    lib=engine/target/x86_64-pc-windows-msvc/release/akplugins.dll
    ;;
  linux)
    mkdir "$work/update" "$work/full"
    archive=$bin/akproxy-linux-amd64
    tar -czf "$archive.tar.gz" -C "$bin" akproxy
    tar -czf "$archive-full.tar.gz" -C "$bin" akproxy akproxy-cli
    tar -xzf "$archive.tar.gz" -C "$work/update"
    tar -xzf "$archive-full.tar.gz" -C "$work/full"
    lib=engine/target/x86_64-unknown-linux-gnu/release/libakplugins.so
    ;;
  *) exit 1 ;;
esac

check_copy() {
  local expected
  expected=$(sha256sum < "$1")
  [[ $(sha256sum < "$2") == "$expected" ]]
}

ext=$(go env GOEXE)
[[ $(ls -A "$work/update") == "akproxy$ext" ]]
check_copy "$bin/akproxy-cli$ext" "$work/full/akproxy-cli$ext"
digest=$(sha256sum "$lib" | cut -d' ' -f1)
for dir in "$work/full" "$work/update"; do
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
