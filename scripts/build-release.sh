#!/usr/bin/env bash
set -euo pipefail

version="${1:-$(tr -d '[:space:]' < VERSION)}"
case "$version" in
  v*|V*) version="${version:1}" ;;
esac
if [[ $# -gt 0 ]]; then
  shift
fi

plugin_id="${PLUGIN_ID:-qwencloud-apikey}"
dist_dir="${DIST_DIR:-dist}"
if [[ $# -gt 0 ]]; then
  targets=("$@")
else
  targets=("linux/amd64")
fi

mkdir -p "$dist_dir"
dist_abs="$(cd "$dist_dir" && pwd)"
rm -f "$dist_abs/${plugin_id}_"*.zip "$dist_abs/checksums.txt"

build_target() {
  local goos="$1"
  local goarch="$2"
  local cc="${CC:-}"

  if [[ "$goos" == "linux" && "$goarch" == "arm64" && -z "$cc" ]]; then
    if command -v aarch64-linux-gnu-gcc >/dev/null 2>&1; then
      cc="aarch64-linux-gnu-gcc"
    fi
  fi

  local tmp
  tmp="$(mktemp -d)"
  if [[ -n "$cc" ]]; then
    CGO_ENABLED=1 GOOS="$goos" GOARCH="$goarch" CC="$cc" \
      go build -trimpath -buildmode=c-shared -ldflags="-s -w" -o "$tmp/${plugin_id}.so" .
  else
    CGO_ENABLED=1 GOOS="$goos" GOARCH="$goarch" \
      go build -trimpath -buildmode=c-shared -ldflags="-s -w" -o "$tmp/${plugin_id}.so" .
  fi
  (cd "$tmp" && zip -q -j "$dist_abs/${plugin_id}_${version}_${goos}_${goarch}.zip" "${plugin_id}.so")
  rm -rf "$tmp"
}

for target in "${targets[@]}"; do
  goos="${target%%/*}"
  goarch="${target##*/}"
  if [[ -z "$goos" || -z "$goarch" || "$goos" == "$target" ]]; then
    echo "invalid target: $target (expected GOOS/GOARCH)" >&2
    exit 1
  fi
  build_target "$goos" "$goarch"
done

(cd "$dist_abs" && sha256sum "${plugin_id}_"*.zip > checksums.txt)
ls -l "$dist_abs"
