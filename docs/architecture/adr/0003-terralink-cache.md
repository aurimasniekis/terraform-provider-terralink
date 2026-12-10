# ADR 0003: Visible `.terralink.cache` maintained by the provider

**Status:** Accepted

## Context

- Every plan and apply needs the same contract, and Terraform starts several provider processes per run.
- Remote sources can change or become unavailable between runs.
- Users must not need a separate tool before running Terraform.
- Terraform gives providers no cache or data directory. Writing into `.terraform/` would depend on undocumented layout and break unusual setups.

## Decision

The provider maintains `.terralink.cache` next to `terralink.hcl`.

- The file is canonical JSON with no timestamps and no credentials. It is meant to be committed, like `.terraform.lock.hcl`.
- Each entry stores the source, a fingerprint (hash of source and pin), the digest, the version, and the full document.
- **Hit:** the fingerprint matches and the recomputed digest is correct. No network call is made.
- **Miss:** the provider fetches, verifies and validates the definitions, then writes the cache atomically (temp file, fsync, rename) under a cross-process lock kept in the user cache directory.
- A corrupt file or entry is a warning followed by a re-fetch. In offline or read-only mode it is an error.
- Controls: `TERRALINK_REFRESH=all|<ids>`, `TERRALINK_OFFLINE=1`, `TERRALINK_CACHE=readonly`, `TERRALINK_CACHE_FILE`.
- File sources are read directly and are never cached.

## Consequences

- A remote change never reaches a project silently. Adopting it requires a refresh, a pin change, or deleting the entry.
- CI can require that the cache does not change (`TERRALINK_CACHE=readonly`).
- If the file cannot be written, the provider warns and continues with the fetched definitions.
