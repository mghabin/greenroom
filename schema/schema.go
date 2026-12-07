// Package schema holds the JSON Schema of Greenroom scenario files (CFG-01).
//
// Editors fetch greenroom.schema.json from the repository for completion and
// checks. The binary embeds the same file, so that the MCP server can offer it
// to agents with no network access (MCP-05).
package schema

import _ "embed"

//go:generate go run ../internal/tools/refdocs -page scenario -out ../docs/reference/scenario.md

// JSON is the scenario JSON Schema (draft 2020-12).
//
//go:embed greenroom.schema.json
var JSON string
