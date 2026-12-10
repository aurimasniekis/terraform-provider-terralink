# ADR 0001: Typed dynamic types from a frozen snapshot

**Status:** Accepted

## Context

Link authors must be able to add or change Terraform types without a provider release. Users still expect real Terraform resources: typed attributes, readable plan diffs, replacement rules, validation and editor documentation.

## Decision

The provider builds ordinary framework resource and data source types at runtime from Link schemas. It does this **once**, before serving, from an immutable snapshot (see the [architecture overview](../index.md)).

## Alternatives

| Option | Rejected because |
|---|---|
| A generic `terralink_resource` with a JSON payload attribute | Plans show opaque blobs, there are no per-attribute replacement or validation rules, and the editor offers no help. |
| Generating a provider per Link | Every Link change needs a build and release, which defeats the purpose. |

## Consequences

- A provider process cannot see a Link change. This is intended: [ADR 0003](./0003-terralink-cache.md) makes adopting a change explicit.
- The Terraform Registry cannot list Link types. Per-Link documentation comes from the schema's documentation metadata.
- If initialization fails, the provider exposes zero Link types rather than a partial set.
