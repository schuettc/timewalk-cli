#!/usr/bin/env bash
# Fails when internal/review/record.gen.go and review.gen.go are not what
# api/game-record.schema.json and api/review.schema.json (copies of
# timewalk-table's) generate with the go-jsonschema pinned in go.mod. Run by
# `just verify` and CI. With --write it writes them instead (just schema-gen).
set -euo pipefail
cd "$(dirname "$0")/.."
gen() { # <schema> <out file>
  go tool go-jsonschema --only-models --struct-name-from-title --tags json \
    --capitalization ID -p review -o "$2" "$1"
}
if [[ "${1:-}" == "--write" ]]; then
  gen api/game-record.schema.json internal/review/record.gen.go
  gen api/review.schema.json internal/review/review.gen.go
  exit 0
fi
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
gen api/game-record.schema.json "$tmp/record.gen.go"
gen api/review.schema.json "$tmp/review.gen.go"
status=0
for f in record.gen.go review.gen.go; do
  if ! diff -u "internal/review/$f" "$tmp/$f"; then
    status=1
  fi
done
if [[ $status -ne 0 ]]; then
  echo "internal/review is out of step with api/*.schema.json: run just schema-gen" >&2
fi
exit $status
