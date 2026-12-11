# Architecture

TerraLink lets a service ship Terraform support as a **Link** without writing or releasing a Terraform provider. A Link publishes a declarative schema and implements an HTTP protocol. A single shared provider, `terralink`, turns Link schemas into ordinary typed Terraform resources and data sources.

This page is the design overview. The individual decisions, with the alternatives that were rejected, are recorded as [ADRs](#decision-records).

## Goals and non-goals

**Goals**

- A service adds or changes Terraform resources without a provider release.
- Users get first-class Terraform behaviour: typed attributes, plan diffs, `RequiresReplace`, validation, import, drift detection, sensitive values, and editor hover documentation.
- Each Terraform run has one frozen contract per Link that plan and apply share.
- The protocol is open and language-neutral. The Go SDK is a convenience, not a requirement.
- Services own authentication and authorization.

**Non-goals**

- Changing schemas at runtime, hot-reloading them, or adapting automatically to a gateway that serves something else.
- A TerraLink control plane, registry, or hosted service.
- A CLI that users must run before Terraform. Everything happens inside normal `terraform` commands.

## Components

```text
terraform ──gRPC──► terraform-provider-terralink (one process per provider configuration)
                     │
                     │ before serving:
                     │   terralink.hcl ─► .terralink.cache hit? ─► yes: use it (no network)
                     │                                          └► no:  fetch source, verify pin, validate
                     │   ─► freeze snapshot ─► write .terralink.cache (locked, atomic)
                     │
                     │ while serving:
                     │   ConfigureProvider(alias): link, endpoint, headers ─► handshake (contract check)
                     │   CRUD / import / data source ─HTTP+JSON─► Link gateway (any language)
                     ▼
              Link gateway (e.g. Go SDK: link.New → Freeze → gateway.New → your middleware → net/http)
```

| Component | Location | Responsibility |
|---|---|---|
| Definitions loader | `internal/defs` | Parses `terralink.hcl`. It holds definition sources only and is checked strictly. |
| Source fetcher | `internal/source` | Reads files and HTTPS URLs with size, time and redirect limits and no cross-origin credential forwarding. |
| Cache | `internal/cache` | Reads and writes `.terralink.cache`: canonical JSON, atomic writes, a cross-process lock. |
| Snapshot | `internal/snapshot` | Resolves every Link (cache, then source), verifies digests, and produces an immutable snapshot or nothing. |
| Provider | `internal/provider` | Converts the snapshot into framework schemas once, then serves typed resources and data sources. |
| Runtime client | `internal/client` | Speaks protocol v1 to the gateway configured in the provider block, with a conservative retry policy. |
| SDK | `sdk/` (separate module, stdlib only) | Defines the schema model, canonical digest, protocol types, Link registration and freezing, the HTTP gateway, and a test harness. |

## Lifecycle of a Terraform run

1. **Process start.** Terraform starts the provider. A run usually involves several processes: one to load schemas and one per provider configuration, often started concurrently. The working directory is the root module (`-chdir` is honoured).
2. **Snapshot.** Before `providerserver.Serve`, `main` loads `terralink.hcl` and resolves each Link:
   - A file source is read and verified on every start. It is never cached.
   - A URL source is taken from `.terralink.cache` when the entry's fingerprint (source plus pin) matches and its recomputed digest is correct. No network call is made.
   - Otherwise the source is fetched, its pin checked, the document validated, and the entry written to the cache under a lock. Processes that started concurrently re-read the cache after taking the lock, so they converge on one contract.
   - Any error produces **no** snapshot.
3. **Schema.** `GetProviderSchema` returns the types converted from the snapshot at construction time. If initialization failed, it returns an error diagnostic and **zero** Link types. Terraform reports "Failed to load plugin schemas" and the error explains why.
4. **Configure.** Each provider configuration (alias) chooses one Link and its runtime endpoint, headers and TLS settings, then performs a handshake carrying the contract digest. A gateway that does not serve that digest returns `incompatible_contract`.
5. **Plan.** Each resource gets a computed `terralink_contract` attribute. It is kept from prior state when nothing else changes, and otherwise set to the current digest.
6. **Apply.** Terraform re-plans in the apply process. If that process holds a different contract, the planned `terralink_contract` differs and Terraform core stops with "Provider produced inconsistent final plan", which shows both digests. Every request also carries the contract, which the gateway verifies.

## Why the snapshot is frozen before serving

Terraform requests the provider schema before it sends provider configuration, and it may ask more than once per process. A schema that could change during a process would make plans unreproducible and could corrupt state. The snapshot therefore:

- is built once, before the gRPC server starts;
- has only unexported fields and returns copies from its accessors;
- is never re-read from disk or network, even when `terralink.hcl`, the schema file, `.terralink.cache` or the remote source changes later.

These properties are covered by tests (`internal/snapshot`, `TestProviderSchemaIsStable`).

## Plan and apply consistency

The original design carried the contract digest in Terraform private state. Spike S5 showed this cannot work. Terraform **re-plans in the apply process**, so private state from a saved plan is replaced, and the plugin framework does not expose planned private state to `Create`.

The computed `terralink_contract` attribute uses Terraform core's own consistency check instead. The end-to-end test `TestSavedPlanRejectsContractChange` creates a saved plan under contract A, refreshes to contract B, and verifies that apply fails with both digests in the message and that nothing is created.

## Validation spikes (Terraform 1.17)

| Spike | Result |
|---|---|
| Working directory and process model | The provider's cwd is the `-chdir` directory. Terraform starts several concurrent processes: schema loading plus one per configuration. |
| Init failure | An error diagnostic in `Provider.Schema` yields "Failed to load plugin schemas" and no partial types. |
| Private state across plan and apply | **Not usable**: the apply process re-plans. This is why the `terralink_contract` attribute exists. |
| Computed attribute as contract guard | Works. Terraform reports an inconsistent final plan that shows both values. |
| Custom prefix (`tl`) | Works for plan, apply, import and `providers schema -json`. |
| Prefix mismatch with `required_providers` | Terraform reports "Invalid resource type" before contacting the provider, so the provider cannot add guidance. The mismatch is documented in troubleshooting. |
| `moved` across prefixes | Calls `MoveState`. TerraLink supports it when the address and schema version match. |
| State upgrade | `UpgradeState` with runtime-built schema versions works. |
| State for a type that no longer exists | A hard Terraform error. Links mark types as `removed` (tombstones) instead of deleting them. |

## Decision records

- [ADR 0001: Typed dynamic types from a frozen snapshot](./adr/0001-typed-dynamic-types.md)
- [ADR 0002: `terralink.hcl` declares definition sources only](./adr/0002-definitions-file.md)
- [ADR 0003: Visible `.terralink.cache` maintained by the provider](./adr/0003-terralink-cache.md)
- [ADR 0004: Contract enforcement through `terralink_contract`](./adr/0004-contract-attribute.md)
- [ADR 0005: One Link per provider configuration](./adr/0005-one-link-per-provider.md)
- [ADR 0006: Open HTTP+JSON protocol; services own authentication](./adr/0006-open-protocol.md)
- [ADR 0007: Canonical JSON (RFC 8785) digests and safe numbers](./adr/0007-canonical-digest.md)
- [ADR 0008: Configurable type prefix](./adr/0008-type-prefix.md)
- [ADR 0009: Conservative write retries](./adr/0009-write-retries.md)
- [ADR 0010: Asynchronous operations and write recovery](./adr/0010-async-and-recovery.md)
- [ADR 0011: Write-only attributes and resource identity](./adr/0011-newer-terraform-features.md)
- [ADR 0012: Prior values at plan time, once-returned secrets, version-driven actions and detaching deletes](./adr/0012-prior-values-secrets-versions-detach.md)
- [ADR 0013: The contract digest excludes documentation](./adr/0013-digest-excludes-docs.md)
