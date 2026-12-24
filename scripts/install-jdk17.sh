#!/usr/bin/env bash
# Installs the pinned offline Temurin JDK 17 runtime used by the Godzilla bridge.
#
# Usage: scripts/install-jdk17.sh [dest-dir]
#   dest-dir defaults to $GHOUL_JDK17_DIR, else <repo>/.cache/jdk17.
# The archive and its SHA256 are pinned; nothing is fetched at runtime by Ghoul
# itself. Set GHOUL_JDK17_DIR (or the settings page field) to the resulting dir.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
dest="${1:-${GHOUL_JDK17_DIR:-$root/.cache/jdk17}}"
arch="$(uname -m)"
case "$arch" in
  x86_64|amd64)
    url="https://github.com/adoptium/temurin17-binaries/releases/download/jdk-17.0.21.1%2B2/OpenJDK17U-jdk_x64_linux_hotspot_17.0.21.1_2.tar.gz"
    sha="0b0ac5eab6db6abaec68c9913bcddb31321e5da411c45073d520d9c125e6f7b4"
    ;;
  aarch64|arm64)
    url="https://github.com/adoptium/temurin17-binaries/releases/download/jdk-17.0.21.1%2B2/OpenJDK17U-jdk_aarch64_linux_hotspot_17.0.21.1_2.tar.gz"
    sha="1d808f4b558e9de63d8ba3ead21ffc8b9de204894eff3c19d52c1480aa17cc58"
    ;;
  *)
    echo "unsupported architecture: $arch (expected x86_64 or aarch64)" >&2
    exit 2
    ;;
esac

if [[ -x "$dest/bin/javac" && -x "$dest/bin/java" ]]; then
  echo "JDK17 already present at $dest"
  "$dest/bin/java" -version 2>&1 | head -2
  exit 0
fi

mkdir -p "$dest"
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
echo "Downloading Temurin 17.0.21.1+2 ($arch)…"
curl -fL --retry 3 --connect-timeout 20 -o "$tmp/jdk17.tar.gz" "$url"
echo "$sha  $tmp/jdk17.tar.gz" | sha256sum -c -
tar -xzf "$tmp/jdk17.tar.gz" -C "$dest" --strip-components=1
"$dest/bin/java" -version 2>&1 | head -1
"$dest/bin/javac" -version 2>&1 | head -1
echo "JDK17 installed at $dest (set GHOUL_JDK17_DIR=$dest or use the settings page)"
