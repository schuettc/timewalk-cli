# timewalk-cli recipes. `just verify` runs what CI runs.

pkg := "github.com/schuettc/timewalk-cli/internal/buildinfo"
version := `git describe --tags --always --dirty 2>/dev/null || echo dev`

default:
    @just --list

# Build ./timewalk with the version baked in (issuer, client id and API URL stay the placeholders).
build:
    go build -ldflags "-X {{pkg}}.Version={{version}}" -o timewalk .

# Generate internal/api/httpapi from api/timewalk-api.yaml (the API contract, copied from timewalk-table).
api-gen:
    go tool oapi-codegen -config api/oapi-codegen.yaml api/timewalk-api.yaml

# Fail when internal/api/httpapi/access.gen.go is not what api/timewalk-api.yaml generates.
api-gen-check:
    ./scripts/api-gen-check.sh

# What CI runs: the generated client's check, gofmt, go vet, go test.
verify: api-gen-check
    test -z "$(gofmt -l .)" || (gofmt -l . && exit 1)
    go vet ./...
    go test ./...

test:
    go test ./...
