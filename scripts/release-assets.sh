#!/bin/bash
# Run in the merged artifact directory, both in ordinary CI and before drafting.
set -euo pipefail
packages=(
  akproxy.dmg akproxy-darwin-universal.zip
  akproxy-windows-amd64-setup.exe akproxy-windows-amd64.zip
  akproxy-linux-amd64.deb akproxy-linux-amd64-full.tar.gz akproxy-linux-amd64.tar.gz
)
for file in "${packages[@]}"; do
  [[ -s "$file" && ! -L "$file" ]] || { echo "Missing release asset: $file" >&2; exit 1; }
done
hash=(sha256sum)
if ! command -v sha256sum >/dev/null; then hash=(shasum -a 256); fi
"${hash[@]}" "${packages[@]}" > SHA256SUMS
"${hash[@]}" -c SHA256SUMS
if [[ ${1:-} == --draft ]]; then
  flags=(--verify-tag --draft)
  if [[ "$GITHUB_REF_NAME" == *-rc.* ]]; then flags+=(--prerelease); fi
  gh release create "$GITHUB_REF_NAME" "${flags[@]}" --title "$GITHUB_REF_NAME" --generate-notes \
    "${packages[@]}" SHA256SUMS
fi
