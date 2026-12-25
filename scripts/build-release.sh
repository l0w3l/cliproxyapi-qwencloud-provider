#!/usr/bin/env bash
set -euo pipefail

version="${1:-$(tr -d '[:space:]' < VERSION)}"
case "$version" in
  v*|V*) version="${version:1}" ;;
esac
if [[ $# -gt 0 ]]; then
  shift
fi

plugin_id="${PLUGIN_ID:-qwen-alibaba}"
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
  local ext="so"
  case "$goos" in
    windows) ext="dll" ;;
    darwin) ext="dylib" ;;
  esac

  if [[ -z "$cc" ]]; then
    case "$goos/$goarch" in
      linux/arm64)
        if command -v aarch64-linux-gnu-gcc >/dev/null 2>&1; then
          cc="aarch64-linux-gnu-gcc"
        fi
        ;;
      windows/amd64)
        for candidate in x86_64-w64-mingw32-gcc x86_64-w64-mingw32-clang; do
          if command -v "$candidate" >/dev/null 2>&1; then
            cc="$candidate"
            break
          fi
        done
        ;;
      windows/arm64)
        for candidate in aarch64-w64-mingw32-gcc aarch64-w64-mingw32-clang; do
          if command -v "$candidate" >/dev/null 2>&1; then
            cc="$candidate"
            break
          fi
        done
        ;;
    esac
  fi

  local tmp
  tmp="$(mktemp -d)"
  if [[ -n "$cc" ]]; then
    CGO_ENABLED=1 GOOS="$goos" GOARCH="$goarch" CC="$cc" \
      go build -trimpath -buildmode=c-shared -ldflags="-s -w" -o "$tmp/${plugin_id}.${ext}" .
  else
    CGO_ENABLED=1 GOOS="$goos" GOARCH="$goarch" \
      go build -trimpath -buildmode=c-shared -ldflags="-s -w" -o "$tmp/${plugin_id}.${ext}" .
  fi
  (cd "$tmp" && zip -q -j "$dist_abs/${plugin_id}_${version}_${goos}_${goarch}.zip" "${plugin_id}.${ext}")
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

if command -v sha256sum >/dev/null 2>&1; then
  (cd "$dist_abs" && sha256sum "${plugin_id}_"*.zip > checksums.txt)
else
  (cd "$dist_abs" && shasum -a 256 "${plugin_id}_"*.zip > checksums.txt)
fi
ls -l "$dist_abs"
