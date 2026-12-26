#!/usr/bin/env bash
# Runs a pinned betterleaks (https://github.com/betterleaks/betterleaks),
# downloading it into bin/tools/ the first time and checking its checksum. The
# git hook and CI both go through this, so they run the same version.
#
#   scripts/betterleaks.sh <betterleaks arguments>
set -euo pipefail

version=2.0.3

case "$(uname -s)-$(uname -m)" in
  Darwin-arm64) asset=darwin_arm64.tar.gz sum=66b4ee570aeb0a8183503c89f39c5f619a526756ddc07ceaf67e7903754b7fce ;;
  Darwin-x86_64) asset=darwin_x64.tar.gz sum=3a6dd8b2ccef0d6afedb5cffa32b5fcdafd19dda249f4df6a7366ab3f3c364a4 ;;
  Linux-x86_64) asset=linux_x64.tar.gz sum=08300905d9c526a19712779ba05084a734ed9fdcc633da72a8ec4a708a6ba2ac ;;
  Linux-aarch64 | Linux-arm64) asset=linux_arm64.tar.gz sum=8790663ed57553f56aa8b750773c745fc900a5bf88055a224317fea37f096927 ;;
  MINGW*-x86_64 | MSYS*-x86_64) asset=windows_x64.zip sum=16a54819cfa171e42f71ff2814ae88c4bd6d29761b53d2c62b0d0b50f059b2f6 ;;
  *)
    echo "betterleaks.sh: no pinned build for $(uname -s) $(uname -m)" >&2
    exit 2
    ;;
esac

repo="$(cd "$(dirname "$0")/.." && pwd)"
dir="$repo/bin/tools/betterleaks-$version"
bin="$dir/betterleaks"
case "$asset" in *.zip) bin="$bin.exe" ;; esac

if [ ! -x "$bin" ]; then
  mkdir -p "$dir"
  archive="$dir/$asset"
  curl -sSfL -o "$archive" \
    "https://github.com/betterleaks/betterleaks/releases/download/v$version/betterleaks_${version}_$asset"
  if command -v sha256sum >/dev/null; then
    got="$(sha256sum "$archive")"
  else
    got="$(shasum -a 256 "$archive")"
  fi
  if [ "${got%% *}" != "$sum" ]; then
    echo "betterleaks.sh: checksum mismatch for $archive; not running it" >&2
    exit 2
  fi
  case "$asset" in
    *.zip) unzip -oq "$archive" -d "$dir" ;;
    *) tar -xzf "$archive" -C "$dir" ;;
  esac
  chmod +x "$bin"
fi

# Validation sends what is found to the provider it belongs to. Never do that
# just because the environment asks for it.
unset BETTERLEAKS_VALIDATE BETTERLEAKS_ANALYZE
exec "$bin" "$@"
