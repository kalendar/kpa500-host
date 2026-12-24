#!/usr/bin/env bash
# Template. build.sh pins the release source and the binary checksums.
set -euo pipefail
export PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
repo='@REPO@'
tag='@VERSION@'
case "$(uname -m)" in
  x86_64|amd64) arch=amd64; digest='@AMD64@' ;;
  aarch64|arm64) arch=arm64; digest='@ARM64@' ;;
  armv7l|armv8l) arch=armv7; digest='@ARMV7@' ;;
  *) echo "Supported CPUs: amd64, arm64 and ARMv7." >&2; exit 1 ;;
esac
if [[ $(uname -s) != Linux || ! -d /run/systemd/system ]]; then
    echo "Run this installer on a Linux system running systemd." >&2
    exit 1
fi
if [[ $EUID != 0 ]]; then echo "Run sudo bash install.sh" >&2; exit 1; fi
case "${1:-}" in
  '') action=install ;;
  --update) action=apply-update ;;
  *) echo 'Usage: sudo bash install.sh [--update]' >&2; exit 1 ;;
esac
if [[ ! $digest =~ ^[a-f0-9]{64}$ ]]; then echo 'Run the built installer from a release or ./build.sh.' >&2; exit 1; fi
. /etc/os-release
printf '\nDetected %s (%s)\n' "${PRETTY_NAME:-Linux}" "$arch"
if [[ -d /usr/share/omarchy || -e /etc/omarchy-release || -d "/home/${SUDO_USER:-root}/.local/share/omarchy" ]]; then
    echo 'Omarchy detected. Check UFW access for your Windows computer after setup.'
fi
tmp=$(mktemp -d /var/tmp/kpa500.XXXXXXXX)
trap 'rm -f "$tmp/host"; rmdir "$tmp"' EXIT
asset=kpa500-host-linux-$arch
src=$(cd "$(dirname "$0")" && pwd)
if [[ -f "$src/$asset" ]]; then
    cp "$src/$asset" "$tmp/host"
elif [[ -n "$repo" ]]; then
    echo "Downloading $asset $tag from $repo"
    curl -q -fsSL --proto '=https' --max-time 90 --max-filesize 16777216 \
        "https://github.com/$repo/releases/download/$tag/$asset" -o "$tmp/host"
else
    echo "Local release. Extract the full package alongside install.sh." >&2
    exit 1
fi
(cd "$tmp" && printf '%s  host\n' "$digest" | sha256sum --check --status) || {
    echo 'Checksum verification failed. Installation cancelled.' >&2
    exit 1
}
echo 'Binary checksum verified.'
chmod 0700 "$tmp/host"
"$tmp/host" "$action"
