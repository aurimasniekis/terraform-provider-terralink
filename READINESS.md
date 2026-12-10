# Production readiness

_Assessed 2026-12-10, at the commit that adds this file._

## Verdict

**Not production-ready yet.** The engineering work is complete, and everything that can be verified on one machine has been. Code, tests, documentation and release tooling are at release-candidate quality. What is missing is evidence that only exists after publishing, plus outside review:

1. CI has never run on GitHub, so Linux and Windows have not been exercised at runtime.
2. Nothing has been released: there is no signing key, Registry listing or tagged SDK.
3. No independent security review has been done.
4. No real service has run a Link in production.

Items 1 and 2 are mechanical and need the repository owner: a push, a GPG key and the Registry setup. Items 3 and 4 need people outside this project. Until all GA criteria below are met, Terralink should be used for evaluation and pilots, with pinned definitions and a committed `.terralink.cache`.

## GA criteria

| # | Criterion | Status | Evidence or gap |
|---|---|---|---|
| 1 | Every behaviour in the design's "required proofs" list has a named, passing test | ✅ Met | [PROGRESS.md](PROGRESS.md), "Verified behaviours". Key tests were mutation-checked (they fail when the protection is removed). |
| 2 | Acceptance and e2e suites pass on the oldest supported Terraform, the first version of each gated feature, and the latest | 🟡 Met on macOS only | Passed locally on Terraform 1.6.6, 1.8.5, 1.10.5, 1.11.4, 1.12.2 and 1.17.0 (darwin/arm64). Write-only ran on 1.11.4 and identity on 1.12.2, the first versions that support them. CI runs the same matrix on Linux, plus macOS and Windows on 1.17, but has never run. |
| 3 | Unit tests pass on Linux, macOS and Windows with the minimum and current Go | 🟡 Met on macOS only | Go 1.26.9 and 1.27.4 pass locally on every module. Linux and Windows test binaries compile, but have not been run. |
| 4 | Soak: sustained create, update, scale and destroy through Terraform with injected faults, with no duplicates, no drift and no leaks | ✅ Met locally | `TestSoak`, 20 minutes (results below). CI runs 10 minutes on every push to `main`, but has never run. |
| 5 | Threat model, with every control tied to a test | ✅ Met | [Threat model](docs/architecture/threat-model.md) |
| 6 | No known reachable vulnerabilities | ✅ Met | `govulncheck` is clean on all five modules with Go 1.27.4. A weekly CI scan is configured but has never run. |
| 7 | Independent security review of the provider and the protocol | ❌ Not met | None has been done. |
| 8 | Signed release on the Terraform Registry, installed from the Registry and smoke-tested | ❌ Not met | Archives, checksums and the manifest are built, installed and applied locally (`scripts/release-smoke.sh`). Blocked on the GPG key and Registry setup. |
| 9 | SDK and adapter modules tagged; adapters free of `replace` directives | ❌ Not met | Blocked on the first release. |
| 10 | Documentation for users, Link authors and operators, published | 🟡 Written, not published | The site builds with a dead-link check and versioning, and covers all three audiences: an introduction, task guides, authoring for Go and any language, a reference and project pages. It was reviewed in a browser. GitHub Pages has not been deployed. External links are not checked. |
| 11 | Protocol v1 and `terralink.schema/v1` reviewed for stability before 1.0 | ❌ Not met | Both are specified (OpenAPI, JSON Schema, canonical-form vectors) and have conformance suites. A second implementation in Python, built from the specification alone, passes them, and the four mismatches it found are fixed. Nobody outside the project has reviewed them. |
| 12 | At least one real (non-example) Link in production use | ❌ Not met | Only the example Links (Foo, Platform) and the test Link (Ops) exist. |

## Soak results

| Run | Duration | Cycles | Gateway requests | Injected faults | Duplicates or lost objects | Drift after apply | Goroutines (gateway process) |
|---|---|---|---|---|---|---|---|
| Local, Terraform 1.17.0, darwin/arm64 | 1 minute | 59 | 2,552 | 109 (50 unavailable, 31 rate-limited, 28 dropped responses) | none | none | 4 → 4 |
| Local, Terraform 1.17.0, darwin/arm64 | 20 minutes | 1,121 | 50,352 | 2,334 (1,038 unavailable, 754 rate-limited, 542 dropped responses) | none | none | 4 → 4 (heap 833 KiB at the end) |

Each cycle applies 5–20 widgets with a changed tag, so every existing widget is updated, and the count changes between cycles. A plan with `-detailed-exitcode` must then show no changes. Every tenth cycle destroys everything. A random 5% of requests fail with `unavailable` or `rate_limited`, or are processed with the response dropped (reads and deletes only). Dropped creates are out of scope: without a natural key or idempotency they correctly stop the apply (see `TestAccAmbiguousCreateIsNotRetried`).

## Known limitations

These are by design, and documented:

- A Link type removed while state still references it is a hard Terraform error. Mitigations are tombstones (`removed`) and the upgrading guide.
- A prefix that does not match the `required_providers` local name is reported by Terraform before the provider runs, so Terralink cannot improve that message.
- `sensitive` values are stored in state, as in every provider. Use `write_only` (Terraform 1.11 and later) where the service allows it.
- Behind an HTTP proxy, the SSRF guard cannot see the destination address.
- OpenTofu is untested.

## What would change the verdict

1. Push, let CI run, and fix whatever Linux and Windows reveal. That closes criteria 2, 3 and 4 in CI, and 6 on schedule.
2. Configure the signing key and Registry, then cut `v0.1.0` and tag `sdk/v0.1.0`. That closes 8 and 9, and lets 10 publish.
3. Pilot one real service Link with a team, and commission a security review (criteria 7, 11 and 12). Then release 1.0.0.
