#!/usr/bin/env bash
# Build the unsigned conduit-rescue binaries for one release and write their checksums.
#
#   scripts/release/rescue/build.sh <tag> <out-dir>
#
# <tag> is rescue-v<version>, for example rescue-v0.1.0. The version reaches the binary
# through rescue.Version. <out-dir> must not exist yet. It receives:
#
#   conduit-rescue-darwin-universal   macOS, x86_64 and arm64 in one file
#   conduit-rescue-linux-x86_64
#   conduit-rescue-linux-arm64
#   SHA256SUMS                        one line per binary, sorted by name
#
# The same source and Go version give the same bytes, whatever folder the source or the
# output is in: no cgo, no paths, no build id and no version control stamp. Run it from
# the root of the module that holds cmd/conduit-rescue, the private tree or its public
# copy. It signs nothing.
set -euo pipefail

tag_prefix="rescue-v"
tag="${1:-}"
out="${2:-}"
if [ -z "$tag" ] || [ -z "$out" ] || [ $# -ne 2 ]; then
  echo "usage: build.sh <${tag_prefix}version> <out-dir>" >&2
  exit 2
fi
case "$tag" in
  "$tag_prefix"*) version="${tag#"$tag_prefix"}" ;;
  *) echo "the tag must start with $tag_prefix, got: $tag" >&2; exit 2 ;;
esac
# A release version: three numbers and an optional prerelease part.
if ! [[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$ ]]; then
  echo "the tag must name a version like ${tag_prefix}1.2.3 or ${tag_prefix}1.2.3-beta.1, got: $tag" >&2
  exit 2
fi
if [ -e "$out" ]; then
  echo "the output folder already exists: $out" >&2
  exit 1
fi

# Every go call of this script, go list and go run included, ignores the caller's go
# settings: no go env file, no experiment, no FIPS module, no workspace file, modules on,
# the base level of each architecture and the go on PATH as the compiler with its own root,
# never a toolchain go would download. That go is the version printed at the end. The
# caller's GOFLAGS, GOOS, GOARCH and GOROOT are removed, so go list and go run see the
# host's defaults; build() sets its own target.
export GOENV=off GOEXPERIMENT='' GOFIPS140=off GOWORK=off GOTOOLCHAIN=local GO111MODULE=on \
  GOAMD64=v1 GOARM64=v8.0
unset GOFLAGS GOOS GOARCH GOROOT

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
cd "$root"
module="$(go list -m)"

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then sha256sum "$@"; else shasum -a 256 "$@"; fi
}

mkdir -p "$out"
out="$(cd "$out" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT

# Only these settings and the ones exported above reach the build, so a GOFLAGS, a cgo or
# an architecture setting in the caller's environment cannot change the bytes. The
# rescue_public tag leaves out the rows of the agents Conduit does not name in public, so
# the release holds only the public rows and a build in the private tree equals a build of
# the public copy, which has no other rows.
build() { # goos goarch output
  env CGO_ENABLED=0 GOOS="$1" GOARCH="$2" GOFLAGS= \
    go build -tags rescue_public -trimpath -buildvcs=false \
    -ldflags "-s -w -buildid= -X $module/internal/rescue.Version=$version" \
    -o "$3" ./cmd/conduit-rescue
}

build darwin amd64 "$work/darwin-amd64"
build darwin arm64 "$work/darwin-arm64"
go run ./scripts/release/rescue/fatmacho "$out/conduit-rescue-darwin-universal" \
  "$work/darwin-amd64" "$work/darwin-arm64"
build linux amd64 "$out/conduit-rescue-linux-x86_64"
build linux arm64 "$out/conduit-rescue-linux-arm64"

(cd "$out" && sha256 conduit-rescue-darwin-universal conduit-rescue-linux-arm64 conduit-rescue-linux-x86_64 > SHA256SUMS)
echo "built conduit-rescue $version with $(go env GOVERSION) in $out"
cat "$out/SHA256SUMS"
