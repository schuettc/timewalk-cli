#!/bin/sh
# make-manifest.sh — build the update-manifest JSON (internal/update/manifest.go's
# Manifest shape) from a goreleaser checksums.txt.
#
#   scripts/make-manifest.sh <version> <checksums-file> > latest.json
#
# <version> is the release version, e.g. "0.18.0" or "0.18.0-dev.1" (no
# leading "v" — matches CLI --version output and the tag stripped of its
# "v" prefix).
#
# <checksums-file> is goreleaser's dist/checksums.txt: lines of
# "<sha256>  <filename>" where filename is
# "timewalk_<version>_<os>_<arch>[.exe]" (the archives.name_template in
# .goreleaser.yaml). Binary URLs are emitted as
# https://get.timewalk.gg/<filename> — the CDN/S3 layout this
# pipeline uploads binaries into (flat, versioned names, no per-channel
# subpath — only the manifest JSON itself is channel-namespaced).
set -eu

BASE_URL="https://get.timewalk.gg"

if [ $# -ne 2 ]; then
  echo "usage: make-manifest.sh <version> <checksums-file>" >&2
  exit 1
fi

VERSION="$1"
CHECKSUMS="$2"

if [ -z "$VERSION" ]; then
  echo "error: version must not be empty" >&2
  exit 1
fi

if [ ! -f "$CHECKSUMS" ]; then
  echo "error: checksums file not found: $CHECKSUMS" >&2
  exit 1
fi

PREFIX="timewalk_${VERSION}_"

BINARIES_JSON=""
while IFS= read -r LINE || [ -n "$LINE" ]; do
  [ -n "$LINE" ] || continue

  SHA=$(printf '%s' "$LINE" | awk '{print $1}')
  FILE=$(printf '%s' "$LINE" | awk '{print $2}')

  case "$FILE" in
    "$PREFIX"*) ;;
    *) continue ;;
  esac

  # Strip the "timewalk_<version>_" prefix and an optional ".exe" suffix to get
  # "<os>_<arch>" — the manifest key runtime.GOOS + "_" + runtime.GOARCH
  # expects (see internal/update/manifest.go platformKey()).
  REST=${FILE#"$PREFIX"}
  KEY=${REST%.exe}

  ENTRY=$(printf '{"url":"%s/%s","sha256":"%s"}' "$BASE_URL" "$FILE" "$SHA")

  if [ -z "$BINARIES_JSON" ]; then
    BINARIES_JSON=$(printf '"%s":%s' "$KEY" "$ENTRY")
  else
    BINARIES_JSON=$(printf '%s,"%s":%s' "$BINARIES_JSON" "$KEY" "$ENTRY")
  fi
done < "$CHECKSUMS"

if [ -z "$BINARIES_JSON" ]; then
  echo "error: no entries in $CHECKSUMS matched prefix $PREFIX" >&2
  exit 1
fi

printf '{"version":"%s","binaries":{%s}}\n' "$VERSION" "$BINARIES_JSON"
