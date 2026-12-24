#!/usr/bin/env bash
# Run from the source tree as a regular user in a clean disposable VM.
# A private mount namespace substitutes a local release fixture only for curl.
set -euo pipefail
[[ ${1:-} == --disposable-vm && ! -e /etc/kpa500-host.json && ! -e /usr/local/bin/kpa500-host && ! -e /usr/local/bin/kpa500 ]]
fixture=$(mktemp -d)
trap 'rm -rf "$fixture"' EXIT
export REPOSITORY=example/kpa500-host
for tag in v0.1.0 v0.1.1; do
    VERSION=$tag ./build.sh
    cp -R dist/release "$fixture/$tag"
done
cp "$fixture/v0.1.0/install.sh" "$fixture/"
cat > "$fixture/curl" <<'SCRIPT'
#!/bin/bash
set -eu
while (( $# )); do
    case "$1" in
        -o) shift; out=$1 ;;
        https:*) url=$1 ;;
    esac
    shift
done
case "$url" in
    https://github.com/example/kpa500-host/releases/download/v0.1.0/kpa500-host-linux-*) dir=v0.1.0 ;;
    https://github.com/example/kpa500-host/releases/latest/download/*) dir=v0.1.1 ;;
    *) exit 22 ;;
esac
cp "$PWD/$dir/${url##*/}" "$out"
SCRIPT
chmod +x "$fixture/curl"
cd "$fixture"
sudo unshare -m --propagation private bash -eu -o pipefail <<'TEST'
mount --bind "$PWD/curl" "$(command -v curl)"
printf 'simulate\n127.0.0.1\n\n\n\n\n\ny\n' | bash install.sh >/dev/null
[[ $(kpa500 version) == v0.1.0 ]]
original=$(sha256sum /etc/kpa500-host.json)
mv v0.1.1/SHA256SUMS v0.1.1/valid
echo broken > v0.1.1/SHA256SUMS
if printf 'y\n' | kpa500 update; then exit 1; fi
[[ $(kpa500 version) == v0.1.0 ]]
mv v0.1.1/valid v0.1.1/SHA256SUMS
printf 'y\n' | kpa500 update
[[ $(kpa500 version) == v0.1.1 ]]
[[ $(sha256sum /etc/kpa500-host.json) == "$original" ]]
printf 'y\n' | kpa500 update | grep 'Already up to date'
kpa500 test
printf 'y\ny\n' | kpa500 uninstall
echo 'PASS release installer, corrupt update refusal, version upgrade, credentials, no-op update'
TEST
