#!/usr/bin/env bash
# Fetch the OWASP Juice Shop release used by the bench (native Node runtime).
#
# The release tarball is pinned by version and checksum so target behaviour does
# not drift between bench runs.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
BENCH="$ROOT/bench"
VERSION=${JUICE_VERSION:-20.5.0}
NODE_TAG=${JUICE_NODE_TAG:-node26_linux_x64}
URL="https://github.com/juice-shop/juice-shop/releases/download/v${VERSION}/juice-shop-${VERSION}_${NODE_TAG}.tgz"
CACHE="$BENCH/.cache"
DEST="$BENCH/targets/juice-shop"

mkdir -p "$CACHE" "$DEST"
if [ ! -f "$CACHE/juice-shop-${VERSION}.tgz" ]; then
  echo "[fetch] downloading $URL"
  curl -fL --retry 3 -o "$CACHE/juice-shop-${VERSION}.tgz" "$URL"
fi

echo "[fetch] extracting to $DEST"
tar xzf "$CACHE/juice-shop-${VERSION}.tgz" -C "$DEST" --strip-components=1
node -e "const p=require('$DEST/package.json'); if(p.version!=='$VERSION'){console.error('version mismatch');process.exit(1)}"
echo "[fetch] juice-shop $VERSION ready"
