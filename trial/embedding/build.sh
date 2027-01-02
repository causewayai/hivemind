#!/bin/sh
# Builds hivemindd into OUT as it is today (baseline), with the pure-Go provider
# linked in (go) and with the ONNX Runtime one (ort), with the release's build
# tags. GOOS, GOARCH, CC and EXE pick the target.
#   ./build.sh OUT [baseline|go|ort]...
set -eu
mkdir -p "${1:?usage: build.sh OUT [VARIANT...]}"
out=$(cd "$1" && (pwd -W 2>/dev/null || pwd))
shift
[ $# -gt 0 ] || set -- baseline go ort
cd "$(dirname "$0")"
# Forward slashes and a drive letter on Windows, as Go and JSON want them.
here=$(pwd -W 2>/dev/null || pwd)
root=$(cd ../.. && (pwd -W 2>/dev/null || pwd))
CGO_CFLAGS="-I$(cd ../.. && go list -m -f '{{.Dir}}' github.com/mattn/go-sqlite3 | tr '\\' '/')"
export CGO_CFLAGS CGO_ENABLED=1
for variant in "$@"; do
	# The overlay makes the daemon's files appear in a package of this module,
	# which is allowed to import its internal packages. Nothing is copied.
	pkg=$here/daemon
	files=
	for f in "$root"/cmd/hivemindd/*.go; do
		case $f in *_test.go) ;; *) files="$files\"$pkg/$(basename "$f")\":\"$f\"," ;; esac
	done
	[ "$variant" = baseline ] || files="$files\"$pkg/trial_link.go\":\"$here/link/$variant.go.txt\","
	printf '{"Replace":{%s}}' "${files%,}" >"$out/overlay-$variant.json"
	go build -tags sqlite_fts5 -overlay "$out/overlay-$variant.json" -o "$out/hivemindd-$variant${EXE:-}" ./daemon
done
