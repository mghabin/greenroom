# ADR-001: Write Greenroom in Go and ship one static binary

- Status: Accepted
- Date: 2026-11-19

## Decision

Write Greenroom in Go and ship one static binary.

## Why

Builds all four platforms from one CI job; starts in milliseconds; the standard library covers HTTP, TLS, crypto, JSON and embedding, so few dependencies; the official MCP SDK is Tier 1.

## Options rejected

.NET 10 Native AOT (no cross-OS builds, hand-built release pipeline); TypeScript with Bun (larger binaries, npm supply chain); Rust (months of learning for no gain users can see).
