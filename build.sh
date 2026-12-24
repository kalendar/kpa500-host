#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
version=${VERSION:-v0.1.0-dev}
repo=${REPOSITORY:-}
[[ $version =~ ^v[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.-]+)?$ ]] || { echo "Invalid release tag" >&2; exit 1; }
[[ -z $repo || $repo =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]] || { echo "Invalid repository" >&2; exit 1; }
mkdir -p dist
stage=$(mktemp -d dist/build.XXXXXXXX)
trap 'rm -rf "$stage"' EXIT
package=$stage/kpa500-host
mkdir "$package"
for arch in amd64 arm64 armv7; do
    target=$arch
    if [[ $arch == armv7 ]]; then target=arm; fi
    CGO_ENABLED=0 GOOS=linux GOARCH=$target GOARM=7 go build -trimpath -buildvcs=false \
        -ldflags="-s -w -X main.version=$version -X main.repository=$repo" -o "$package/kpa500-host-linux-$arch" .
done
cp deploy/THIRD-PARTY.txt README.md LICENSE "$package/"
hash() {
    if command -v sha256sum >/dev/null; then sha256sum "$@"; else shasum -a 256 "$@"; fi
}
sed -e "s|@REPO@|$repo|g" -e "s|@VERSION@|$version|g" \
    -e "s|@AMD64@|$(hash "$package/kpa500-host-linux-amd64" | cut -d' ' -f1)|" \
    -e "s|@ARM64@|$(hash "$package/kpa500-host-linux-arm64" | cut -d' ' -f1)|" \
    -e "s|@ARMV7@|$(hash "$package/kpa500-host-linux-armv7" | cut -d' ' -f1)|" \
    deploy/install.sh > "$package/install.sh"
chmod +x "$package/install.sh"
(cd "$package" && hash kpa500-host-linux-* install.sh LICENSE THIRD-PARTY.txt README.md > SHA256SUMS)
COPYFILE_DISABLE=1 tar -C "$stage" -czf dist/kpa500-host-linux.tar.gz kpa500-host
mkdir -p dist/release
cp "$package"/* dist/release/
(cd dist && hash kpa500-host-linux.tar.gz >> release/SHA256SUMS)
echo "Built $version in dist/release and dist/kpa500-host-linux.tar.gz"
