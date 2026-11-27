#!/usr/bin/env bash
# Fails when internal/api/httpapi/access.gen.go is not what api/timewalk-api.yaml
# generates with the oapi-codegen pinned in go.mod. Run by `just verify` and CI.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
# the config names its output, so the check generates from a copy pointed at $tmp
sed "s|^output: .*|output: $tmp/access.gen.go|" api/oapi-codegen.yaml > "$tmp/config.yaml"
go tool oapi-codegen -config "$tmp/config.yaml" api/timewalk-api.yaml
if ! diff -u internal/api/httpapi/access.gen.go "$tmp/access.gen.go"; then
  echo "internal/api/httpapi is out of step with api/timewalk-api.yaml: run just api-gen" >&2
  exit 1
fi
