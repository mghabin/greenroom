# ADR-003: Own JWS writer for outbound tokens; go-jose for inbound validation

- Status: Accepted
- Date: 2026-11-19

## Decision

Own JWS writer for outbound tokens; go-jose for inbound validation.

## Why

Negative checks need deliberately invalid tokens; validation needs a maintained library.

## Options rejected

One library for both.
