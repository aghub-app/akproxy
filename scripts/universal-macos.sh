#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
VERSION=${1:?version required}
# The normal build already produced the host architecture.
other_arch=amd64
if [[ "$(go env GOARCH)" == amd64 ]]; then other_arch=arm64; fi
GOARCH="$other_arch" CGO_ENABLED=1 CGO_CFLAGS=-mmacosx-version-min=12.0 CGO_LDFLAGS=-mmacosx-version-min=12.0 \
  go build -tags production -ldflags "-s -w -X main.version=$VERSION" -o build/bin/akproxy-other .
GOARCH="$other_arch" CGO_ENABLED=1 CGO_CFLAGS=-mmacosx-version-min=12.0 CGO_LDFLAGS=-mmacosx-version-min=12.0 \
  go build -ldflags "-X akproxy/internal/cli.Version=$VERSION" -o build/bin/akproxy-cli-other ./cmd/akproxy
# Keep fat Mach-O outputs away from go build, which refuses to overwrite them.
mkdir -p build/bin/universal
for bin in akproxy akproxy-cli; do
  dest="build/bin/universal/$bin"
  lipo -create "build/bin/$bin" "build/bin/$bin-other" -output "$dest"
  case "$(lipo -archs "$dest")" in
    "arm64 x86_64"|"x86_64 arm64") ;;
    *) echo "Expected arm64 + x86_64 in $dest" >&2; exit 1 ;;
  esac
done
