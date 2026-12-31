#!/bin/bash
set -euo pipefail

cd "$(dirname "$0")/.."
name=akproxy
if [[ "${1:-dev}" == dev ]]; then
  name=akproxy-dev
fi
app="build/bin/$name.app"
src=${2:-build/bin}
test -f "$src/akproxy"
test -f "$src/akproxy-cli"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
wails3 generate icons -input build/appicon.png -macfilename build/bin/iconfile.icns -windowsfilename build/bin/icon.ico
cp "$src/akproxy" "$app/Contents/MacOS/$name"
cp "$src/akproxy-cli" "$app/Contents/MacOS/akproxy-cli"
cp build/bin/iconfile.icns "$app/Contents/Resources/iconfile.icns"
cp build/darwin/Info.plist "$app/Contents/Info.plist"
lib=engine/target/libakplugins.dylib
dest="$app/Contents/Frameworks/libakplugins.dylib"
rm -f "$dest"
if [[ "$name" == akproxy-dev ]]; then
  lib=engine/target/release/libakplugins.dylib
  if [[ -f "$lib" ]]; then [[ " $(lipo -archs "$lib") " == *" $(uname -m) "* ]]; fi
else
  test -s "$lib" || { echo "Missing universal $lib" >&2; exit 1; }
  case "$(lipo -archs "$lib")" in
    "arm64 x86_64"|"x86_64 arm64") ;;
    *) echo "Expected arm64 + x86_64 in $lib" >&2; exit 1 ;;
  esac
  for arch in arm64 x86_64; do
    otool -arch "$arch" -l "$lib" | awk '
      $1 == "minos" { found = 1; if ($2 + 0 > 12) exit 1 }
      END { if (!found) exit 1 }'
    # Skip the Mach-O header and the dylib install name.
    otool -arch "$arch" -L "$lib" | awk '
      NR > 2 && $1 !~ /^\/(usr\/lib|System\/Library)\// { print "Unexpected dependency:", $1; exit 1 }'
  done
fi
if [[ -f "$lib" ]]; then
  mkdir -p "$app/Contents/Frameworks"
  cp "$lib" "$dest"
  codesign --force --sign - "$dest"
fi
if [[ "${1:-dev}" == dev ]]; then
  plist="$app/Contents/Info.plist"
  /usr/libexec/PlistBuddy -c "Set :CFBundleIdentifier com.wails.akproxy.dev" "$plist"
  /usr/libexec/PlistBuddy -c "Set :CFBundleExecutable $name" "$plist"
  /usr/libexec/PlistBuddy -c "Set :CFBundleName $name" "$plist"
  /usr/libexec/PlistBuddy -c "Add :CFBundleDisplayName string $name" "$plist"
else
  # The executable and CLI keep the full SemVer. Apple uses a numeric
  # marketing version and a separate build number for each release run.
  short_version="${1%-rc.*}"
  build_version="${GITHUB_RUN_NUMBER:-$short_version}"
  /usr/libexec/PlistBuddy -c "Set :CFBundleVersion $build_version" "$app/Contents/Info.plist"
  /usr/libexec/PlistBuddy -c "Set :CFBundleShortVersionString $short_version" "$app/Contents/Info.plist"
fi
# Sealing the app does not sign nested executables, and a lipo-merged CLI has
# no signature at all.
codesign --force --sign - "$app/Contents/MacOS/akproxy-cli"
codesign --force --sign - "$app"
