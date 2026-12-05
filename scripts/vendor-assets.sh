#!/usr/bin/env bash
# Vendors the front-end libraries the inspector embeds (UI-11: no CDNs).
# Each file comes from its npm package at a pinned version and must match the
# Subresource Integrity hash its project publishes, so a tampered download
# fails here and a tampered commit fails TestVendoredAssets.
#
# To update htmx: change the version and hash below and in
# internal/inspector/assets.go (HTMXIntegrity), then run this script.
set -euo pipefail
cd "$(dirname "$0")/.."
dest=internal/inspector/assets/vendor

sri() { printf 'sha384-%s' "$(openssl dgst -sha384 -binary "$1" | openssl base64 -A)"; }

vendor() {
  local package=$1 version=$2 file=$3 want=$4
  local out="$dest/$(basename "$file")"
  if [ -f "$out" ] && [ "$(sri "$out")" = "$want" ]; then
    return 0
  fi
  local tmp
  tmp=$(mktemp -d)
  curl -fsSL "https://registry.npmjs.org/$package/-/$package-$version.tgz" | tar -xz -C "$tmp"
  local got
  got=$(sri "$tmp/package/$file")
  if [ "$got" != "$want" ]; then
    echo "$package@$version $file: integrity $got, want $want" >&2
    rm -rf "$tmp"
    exit 1
  fi
  mkdir -p "$dest"
  cp "$tmp/package/$file" "$out"
  rm -rf "$tmp"
  echo "vendored $package@$version $file"
}

vendor htmx.org 2.0.10 dist/htmx.min.js sha384-H5SrcfygHmAuTDZphMHqBJLc3FhssKjG7w/CeCpFReSfwBWDTKpkzPP8c+cLsK+V
