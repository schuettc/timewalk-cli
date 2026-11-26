# timewalk-cli recipes. `just verify` runs what CI runs.

pkg := "github.com/schuettc/timewalk-cli/internal/buildinfo"
version := `git describe --tags --always --dirty 2>/dev/null || echo dev`

default:
    @just --list

# Build ./timewalk with the version baked in (issuer, client id and API URL stay the placeholders).
build:
    go build -ldflags "-X {{pkg}}.Version={{version}}" -o timewalk .

# What CI runs: gofmt, go vet, go test.
verify:
    test -z "$(gofmt -l .)" || (gofmt -l . && exit 1)
    go vet ./...
    go test ./...

test:
    go test ./...
