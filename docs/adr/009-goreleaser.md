# ADR-009: Release with GoReleaser

- Status: Accepted
- Date: 2026-11-19

## Decision

Release with GoReleaser.

## Why

One config builds the four platforms, checksums, SBOM, signatures, the multi-architecture image and the Homebrew, Scoop and winget packages.

## Options rejected

Hand-written release workflows.
