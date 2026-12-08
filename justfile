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

# Generate internal/review's record and review types from api/game-record.schema.json and api/review.schema.json (copied from timewalk-table).
schema-gen:
    ./scripts/schema-gen-check.sh --write

# Fail when internal/review/*.gen.go is not what api/*.schema.json generates.
schema-gen-check:
    ./scripts/schema-gen-check.sh

# Copy the seat configurations, role agents and strategy guide `timewalk sim` plays from a timewalk-table checkout into internal/sim/seats/.
sim-seats table:
    rm -rf internal/sim/seats/configs internal/sim/seats/roles
    mkdir -p internal/sim/seats/configs internal/sim/seats/roles
    cp {{table}}/configs/*.json internal/sim/seats/configs/
    cp {{table}}/shared/roles/*.md internal/sim/seats/roles/
    cp {{table}}/shared/strategy.md internal/sim/seats/strategy.md

# What CI runs: the generated code's checks, gofmt, go vet, go test.
verify: api-gen-check schema-gen-check
    test -z "$(gofmt -l .)" || (gofmt -l . && exit 1)
    go vet ./...
    go test ./...

test:
    go test ./...
