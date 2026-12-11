# Changelog

All notable changes are recorded here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org/).

## [Unreleased]

## [0.2.0] - 2026-12-11

Every contract digest changes in this release, so it is a minor version bump under the 0.x rules. Read [Upgrading](docs/guide/upgrading.md) before you update.

### Breaking

- The contract digest no longer covers documentation ([ADR 0013](docs/architecture/adr/0013-digest-excludes-docs.md)). It is the SHA-256 of the canonical *contract form*: the document without descriptions, examples, deprecation messages and the Link name, summary and long description. `link.homepage`, `link.support`, `link.auth_notes_md` and `link.runtime_hint` stay in the digest because they steer which endpoint and credential flow users configure. A documentation fix now keeps the contract. **Every digest changes once**: re-pin `digest` values and refresh `.terralink.cache` (`TERRALINK_REFRESH=all`). Implementations in other languages must apply the contract form; the canonical vectors include it.
- A new error code, `contract_violation` (HTTP 500, never retried), reports a gateway result that breaks the Link contract: an unknown attribute, a wrong type, a null required value, or a changed planned value. The SDK used `internal` for these before, so anything matching `internal` from SDK gateways for this case sees the new code.
- The conformance suite and `terralink conformance` are stricter. A gateway that returns a value for a write-only attribute, changes a `keep_prior` value on update, or leaves objects behind now fails the run (details under Tooling and SDK).

### Schema format

- `keep_prior` (with optional `unless_changed`): update plans keep the prior value of an unconfigured computed attribute instead of showing `(known after apply)` ([ADR 0012](docs/architecture/adr/0012-prior-values-secrets-versions-detach.md)).
- `lifecycle.detach_on_delete`: the type's delete only detaches, and the object remains. `terralink diff` reports adding or removing it as a warning; `docgen` documents both fields.
- Definitions that use either field need provider 0.2.0 or later.
- A definition with a field this version does not know now fails with a hint to upgrade the TerraLink provider or the `terralink` CLI, instead of only the bare unknown-field error.

### Provider

- Update plans keep the prior value of unconfigured `keep_prior` attributes, so service defaults and derived values no longer show `(known after apply)` on every change. Create and replacement plans are unchanged, and Links that don't use `keep_prior` plan exactly as before.
- Destroy and replacement plans for `lifecycle.detach_on_delete` types warn that the object remains in the service.
- The "changed a planned value" error now names the nested attribute, attaches to it (lists, maps and nested attributes; a set element attaches to the set), prints the planned and returned values with the same redaction, and shows `contract_violation` as its error code. The detail also names the attribute (`Attribute: rules[0].priority`), because Terraform can only point at attributes that appear in the configuration. Gateway diagnostics with a nested `path` attach to the nested attribute too.

### SDK

- The SDK compares planned and returned values at any depth. A changed planned value is reported at the deepest differing element, with its JSON Pointer in `path` and both values in the detail (`planned null, returned "high"`). Scalars are printed in full and whole collections up to 2 KiB. Sensitive values print as `(sensitive value)` and write-only values are never read or printed. `link.CheckPlannedPreserved` uses the same check.
- `link.CarryPrior` keeps values the service returns only once (such as a signing secret) across read and update, and `link.VersionChanged` implements the rule for version-driven actions: act only when a version changes from one non-null value to another, so an import followed by an apply does not repeat the action.
- `schema.ContractForm` returns the canonical contract form of a document.
- New `link.PermissionDenied` and `link.Unauthenticated` helpers answer with the existing `permission_denied` (403) and `unauthenticated` (401) codes.
- `linktest` plans `keep_prior` attributes like the provider.

### Tooling and conformance

- The conformance suite supports write-only attributes. It sends their values in `config` only, plans and passes them as null, and fails a gateway that returns a value for one in any response (create, idempotent retry, lookup, read, update or import), naming the attribute without printing the value. A value returned by a failing gateway is not kept in the suite's records.
- The suite plans `keep_prior` attributes like the provider, so a gateway that changes a kept value on update fails "update keeps planned values". For `lifecycle.detach_on_delete` types it skips "read after delete is not_found" and lists the instance as left in place by design.
- The suite and `terralink conformance` delete every object they created, even when a contract check fails mid-case, an idempotent retry creates a duplicate, or the run is cancelled. In `terralink conformance`, the first Ctrl-C stops the run and cleans up, and a second Ctrl-C exits at once ([#14](https://github.com/aurimasniekis/terraform-provider-terralink/pull/14)). Cleanup failures are reported in their own section and fail the run.
- `terralink diff` no longer asks for a version bump when only documentation changed.

### Release

- Snapshot builds (the CI `release-snapshot` job and the signing dry run) work when an `sdk/*` tag points at HEAD. They set `GORELEASER_CURRENT_TAG` to the nearest `v*` tag, and the release guide shows the same for local snapshots.

### Documentation

- Patterns for service defaults, normalised and derived values, secrets returned once and version-driven actions, each with the schema, a Go handler and the rule for other languages.
- New Patterns page in the authoring guide: optimistic concurrency with a revision, mounting under a path prefix, and free-form JSON attributes. The installation guide explains `(unauthenticated)` and locking several platforms for filesystem mirrors.
- A "0.1.x to 0.2.0" section in the upgrading guide.

## [0.1.0] - 2026-12-11

The first release. It is an early 0.x release for evaluation and pilots, not production-ready: before 1.0, minor versions may change the protocol, the schema format or the provider configuration. The provider is published on the Terraform Registry as `aurimasniekis/terralink`. The SDK module is tagged `sdk/v0.1.0`, and the fasthttp and Fiber adapter modules are tagged `v0.1.0` under `sdk/adapters/`.

### Release and supply chain

- Release archives for Linux (amd64, arm64, armv7), macOS, Windows and FreeBSD, with a GPG-signed `SHA256SUMS` and the Registry manifest.
- The root module and the adapter modules require the tagged SDK `v0.1.0` instead of a local `replace`, so `go install github.com/aurimasniekis/terraform-provider-terralink/cmd/terralink@v0.1.0` works. Release binaries are built outside the workspace and record SDK `v0.1.0`.
- GoReleaser ignores the `sdk/*` tags, so tagging the SDK does not start a provider release.
- The Go toolchain is 1.27.5, which fixes the standard-library vulnerabilities reported against earlier 1.27 releases. The minimum supported Go is 1.26.

### Provider

- Typed Link resources and data sources, built from definitions frozen when the provider starts.
- Definitions declared in `terralink.hcl` (URL or file sources, digest pins, schema-fetch headers and TLS) and recorded in a committed `.terralink.cache`, with offline, readonly and refresh modes.
- Short type names with the default `tl` prefix (`tl_foo_widget`), a configurable prefix, and `moved` support for changing it.
- One Link per provider configuration, with aliases for several servers.
- Contract enforcement through `terralink_contract`.
- Retries with backoff, `Retry-After` and immediate cancellation. Creates are retried only when that is safe.
- Asynchronous operations with timeout and resume, natural-key recovery after a lost create response, and read-after-write consistency windows.
- Declarative state upgrades.
- Write-only attributes (Terraform 1.11+) and resource identity with import by identity (Terraform 1.12+).
- Safeguards: SSRF protection for schema-fetch redirects, credential isolation, size and depth limits, and redaction of credentials from logs.

### SDK

- `link`, `gateway`, `schema`, `protocol`, `linktest`, `conformance`, `observe` and `docgen` packages, built on the standard library only.
- fasthttp and Fiber v3 adapters, plus tested mounts for net/http, chi, gorilla/mux, gin and Echo v5.

### Protocol

- Gateways reject request field names that differ only in case, data after the JSON body, and contracts for another Link, including on the handshake.
- Delete may answer with an empty body or `204`, as the specification says.

### Examples

- Foo Link in Python (standard library only), tested with the conformance suite.

### Tooling

- `terralink validate`, `diff`, `conformance` and `docs`.

[Unreleased]: https://github.com/aurimasniekis/terraform-provider-terralink/compare/v0.2.0...HEAD
[0.2.0]: https://github.com/aurimasniekis/terraform-provider-terralink/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/aurimasniekis/terraform-provider-terralink/releases/tag/v0.1.0
