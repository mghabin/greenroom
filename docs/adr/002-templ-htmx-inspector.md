# ADR-002: Server-rendered inspector with templ and htmx

- Status: Accepted
- Date: 2026-11-19

## Decision

Server-rendered inspector with templ and htmx.

## Why

Type-checked templates, no Node build, fast first paint.

## Options rejected

`html/template` (no compile-time checks); a single-page app (second toolchain).
