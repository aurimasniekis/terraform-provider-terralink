# ADR 0007: Canonical JSON (RFC 8785) digests and safe numbers

**Status:** Accepted. Amended by [ADR 0013](./0013-digest-excludes-docs.md): the digest is computed over the document without its documentation members.

## Context

Contract identity must not depend on formatting, key order or the implementation language. Large integers and decimals are not portable across JSON implementations.

## Decision

- The digest is `sha256:` plus the hex SHA-256 of the RFC 8785 (JCS) canonical form of the schema document (since ADR 0013: of its contract form, without documentation members).
- Parsing is strict. It rejects duplicate keys, trailing data, invalid UTF-8, nesting deeper than 64, documents larger than 4 MiB, and unknown fields.
- A schema document may only contain integers within ±(2^53−1). Decimal values, including `number` defaults, are strings.
- On the wire, number values are JSON number literals that the provider decodes with 512-bit precision.

## Consequences

- A static file, a gateway, and an implementation in another language produce the same digest for the same document.
- Authors cannot express a schema whose identity depends on float formatting.
