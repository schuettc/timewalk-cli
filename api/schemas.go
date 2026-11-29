// Package api holds the contracts copied from timewalk-table: the API
// (timewalk-api.yaml, generated into internal/api/httpapi) and the game record
// and review schemas (generated into internal/review). ReviewSchema is embedded
// for the reviewer's --json-schema argument and for checking its answer.
package api

import _ "embed"

// ReviewSchema is api/review.schema.json as copied from timewalk-table.
//
//go:embed review.schema.json
var ReviewSchema []byte
