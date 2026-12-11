# Production readiness

_Last assessed 2026-12-10, against the green CI run on `main` at `e1e8a29`._

## Verdict

**Not production-ready yet.** The engineering work is complete, and everything that can be verified on one machine or in CI has been. Code, tests, documentation and release tooling are at release-candidate quality. What is missing is evidence that only exists after publishing, plus outside review:

1. The first release, `v0.1.0`, is the first signed release. It comes with the Registry listing and the tagged SDK and adapter modules. The signing dry run passed on 2026-12-10, so the key and secrets work. Criteria 8 and 9 below record the evidence from before the release and are updated once the release is verified.
2. No independent security review has been done.
3. No real service has run a Link in production.

Item 1 is mechanical and needs the repository owner: the signing dry run is done, so the next steps are tagging `v0.1.0` and the Registry setup. Items 2 and 3 need people outside this project. Until all GA criteria below are met, TerraLink should be used for evaluation and pilots, with pinned definitions and a committed `.terralink.cache`.

## GA criteria

| # | Criterion | Status | Evidence or gap |
|---|---|---|---|
| 1 | Every behaviour in the design's "required proofs" list has a named, passing test | ✅ Met | [PROGRESS.md](PROGRESS.md), "Verified behaviours". Key tests were mutation-checked (they fail when the protection is removed). |
| 2 | Acceptance and e2e suites pass on the oldest supported Terraform, the first version of each gated feature, and the latest | ✅ Met | CI on `main` at `e1e8a29` (2026-12-10) passed every acceptance job: Linux on Terraform 1.6.*, 1.8.*, 1.10.*, 1.11.*, 1.12.* and 1.17.*, plus 1.17.* on macOS and Windows. Write-only ran on 1.11 and identity on 1.12, the first versions that support them. Locally, the same versions also passed on darwin/arm64. |
| 3 | Unit tests pass on Linux, macOS and Windows with the minimum and current Go | 🟡 Partly met | CI on `main` at `e1e8a29` (2026-12-10) ran the unit tests on Linux, macOS and Windows with the toolchain named in `go.mod` at that commit (go1.27.4). `go.mod` now names go1.27.5, and the CI run on `main` after that bump (2026-12-11) uses it. The minimum supported Go (1.26.9) runs in CI on Linux only, and it passed there. On macOS, the unit tests of all five modules passed with Go 1.26.9 locally. Windows with the minimum Go is not tested, in CI or locally. |
| 4 | Soak: sustained create, update, scale and destroy through Terraform with injected faults, with no duplicates, no drift and no leaks | ✅ Met | `TestSoak`, 20 minutes (results below). The 10-minute soak job in CI passed on `main` at `e1e8a29` (2026-12-10). |
| 5 | Threat model, with every control tied to a test | ✅ Met | [Threat model](docs/architecture/threat-model.md) |
| 6 | No known reachable vulnerabilities | ✅ Met | `govulncheck` was clean on all five modules with Go 1.27.4 (local run, 2026-12-10). The toolchain was then raised to Go 1.27.5 to pick up standard-library vulnerability fixes. The security workflow, which runs `govulncheck` on every push and pull request to `main`, passed on `e1e8a29` (2026-12-10, Go 1.27.4) and again after the bump, on `8a7e0ae` and `413b74c` (2026-12-11, Go 1.27.5). The weekly scheduled scan is configured. Open Dependabot alerts are for the docs site's dev-server dependencies (vite and esbuild). They are outside `govulncheck`'s scope, which covers the Go modules, and are being bumped separately. |
| 7 | Independent security review of the provider and the protocol | ❌ Not met | None has been done. |
| 8 | Signed release on the Terraform Registry, installed from the Registry and smoke-tested | ❌ Not met | Archives, checksums and the manifest are built, installed and applied locally (`scripts/release-smoke.sh`), and the release-archive CI job passed on `main` (2026-12-10). The signing key and secrets are configured, and the signing dry run passed on 2026-12-10. Still unmet: blocked on the first tagged release and the Registry listing. |
| 9 | SDK and adapter modules tagged; adapters free of `replace` directives | ❌ Not met | Blocked on the first release. |
| 10 | Documentation for users, Link authors and operators, published | ✅ Met | The site builds with a dead-link check and versioning, and covers all three audiences: an introduction, task guides, authoring for Go and any language, a reference and project pages. It was reviewed in a browser. Deployed to GitHub Pages by the docs workflow on `main` (2026-12-10). External links are not checked. |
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
- A prefix that does not match the `required_providers` local name is reported by Terraform before the provider runs, so TerraLink cannot improve that message.
- `sensitive` values are stored in state, as in every provider. Use `write_only` (Terraform 1.11 and later) where the service allows it.
- Behind an HTTP proxy, the SSRF guard cannot see the destination address.
- OpenTofu is untested.

## What would change the verdict

1. The signing dry run has passed (2026-12-10). Next, cut `v0.1.0` and tag `sdk/v0.1.0`, then publish and list the release. That closes 8 and 9.
2. Pilot one real service Link with a team, and commission a security review (criteria 7, 11 and 12). Then release 1.0.0.
