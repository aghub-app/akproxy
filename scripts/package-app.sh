#!/bin/bash
set -euo pipefail

cd "$(dirname "$0")/.."
name=akproxy
if [[ "${1:-dev}" == dev ]]; then
  name=akproxy-dev
fi
app="build/bin/$name.app"
test -f build/bin/akproxy
test -f build/bin/akproxy-cli
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
wails3 generate icons -input build/appicon.png -macfilename build/bin/iconfile.icns -windowsfilename build/bin/icon.ico
cp build/bin/akproxy "$app/Contents/MacOS/$name"
cp build/bin/akproxy-cli "$app/Contents/MacOS/akproxy-cli"
cp build/bin/iconfile.icns "$app/Contents/Resources/iconfile.icns"
cp build/darwin/Info.plist "$app/Contents/Info.plist"
# Use only the matching local build for development. A universal release
# requires a separate signed universal engine.
if [[ "${1:-dev}" == dev && -f engine/target/release/libakplugins.dylib ]]; then
  mkdir -p "$app/Contents/Frameworks"
  cp engine/target/release/libakplugins.dylib "$app/Contents/Frameworks/"
  codesign --force --sign - "$app/Contents/Frameworks/libakplugins.dylib"
else
  rm -f "$app/Contents/Frameworks/libakplugins.dylib"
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
