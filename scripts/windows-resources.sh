#!/bin/bash
# Wails' generate:syso task, with the release tag rendered before go build.
set -euo pipefail
cd "$(dirname "$0")/.."
version=$1
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-rc\.[1-9][0-9]*)?$ ]]
numeric=${version%-rc.*}.0
mkdir -p build/bin
sed -e "s/@VERSION@/$version/g" -e "s/@NUMERIC@/$numeric/g" build/windows/info.json > build/bin/info.json
sed "s/@NUMERIC@/$numeric/g" build/windows/wails.exe.manifest > build/bin/wails.exe.manifest
wails3 generate syso -arch amd64 -icon build/windows/icon.ico -manifest build/bin/wails.exe.manifest \
  -info build/bin/info.json -out wails_windows_amd64.syso
cp wails_windows_amd64.syso cmd/akproxy/wails_windows_amd64.syso
