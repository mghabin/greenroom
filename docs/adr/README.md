# Architecture decision records

Each record states one decision, why it was made and what was rejected. Records are never renumbered; a changed decision gets a new record that supersedes the old one.

| ADR | Decision |
|---|---|
| [001](001-go-static-binary.md) | Write Greenroom in Go and ship one static binary |
| [002](002-templ-htmx-inspector.md) | Server-rendered inspector with templ and htmx |
| [003](003-own-jws-writer.md) | Own JWS writer for outbound tokens; go-jose for inbound validation |
| [004](004-yaml-scenarios.md) | YAML scenarios parsed with goccy/go-yaml and checked with a JSON Schema |
| [005](005-in-memory-state.md) | All state in memory |
| [006](006-synthetic-data-only.md) | Synthetic data only; no telemetry; no AI calls |
| [007](007-apache-2-dco.md) | Apache-2.0 with DCO sign-off |
| [008](008-permanent-check-ids.md) | Check IDs are permanent |
| [009](009-goreleaser.md) | Release with GoReleaser |
| [010](010-playwright-axe.md) | Browser tests with Playwright and axe, in TypeScript |
