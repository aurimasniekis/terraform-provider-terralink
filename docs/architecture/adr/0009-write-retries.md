# ADR 0009: Conservative write retries

**Status:** Accepted

## Context

Retrying a create whose outcome is unknown can create duplicates. Not retrying makes transient failures painful.

## Decision

| Operation | Retried when |
|---|---|
| read, delete, update, handshake, data source read | any transient failure, including ambiguous ones |
| create, Link declares `idempotent_create` | any transient failure. The same `Idempotency-Key` is reused. |
| create, otherwise | only when the request provably was not processed: DNS or dial failure, or a `rate_limited`/`unavailable` response |

Backoff starts at 500 ms, doubles with jitter up to 10 s, and honours `Retry-After` up to 60 s. Runtime calls never follow redirects. TLS certificate errors are not retried.

An ambiguous create failure tells the user that the object may exist and how to import it.

## Consequences

- No silent duplicates.
- Links that support idempotency keys get full retry behaviour by declaring it.
