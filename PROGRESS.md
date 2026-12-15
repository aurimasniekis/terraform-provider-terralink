# Progress ledger

This ledger is honest about state. **Verified** means a named test or recorded run demonstrates the behaviour. Nothing here is production-ready until the M8 readiness criteria are met.

_Last updated: 2026-12-15_

## Milestones

| Milestone | Status |
|---|---|
| M0: foundations and spikes | ✅ Done. Spikes ran against Terraform 1.17. The contract design was revised: private state → `terralink_contract` attribute (ADR 0004). |
| M1: vertical slice | ✅ Done. CI runs on GitHub and is green on Linux, macOS and Windows (CI on `main`, 2026-12-10). |
| M2: schema completeness | ✅ Done. Every attribute kind and nesting mode, defaults, validators, sensitive and deprecated attributes are verified through Terraform with Platform Link. JSON Schema, canonicalization spec and cross-implementation vectors are published. |
| M3: protocol robustness | ✅ Done. Covers retries, idempotent creates, asynchronous operations with timeout and resume, natural-key recovery, read-after-write, cancellation, a fault-injection middleware, the black-box conformance suite and CLI, and an OpenAPI 3.1 description. Each item is verified with Terraform or the reference gateways. |
| M4: SDK reach | ✅ Done locally. Covers `http.Handler`, `Dispatch`, the fasthttp and Fiber v3 adapter modules, and tested mounts for net/http, chi, gorilla/mux, gin and Echo v5 behind service-owned auth middleware. Also `linktest.Conformance`, observer hooks with a runnable example, and the Foo and Platform reference Links. The adapter modules depend on the SDK through a `replace` until it is tagged. |
| M5: evolution | ✅ Done. Covers `terralink diff` (breaking-change detection), declarative migrations, tombstones, multi-contract gateways, `MoveState` across prefixes, write-only attributes (Terraform 1.11+) and resource identity with import by identity (Terraform 1.12+), plus authoring and upgrade guides. |
| M6: security and operations | ✅ Done locally. Covers the [threat model](docs/architecture/threat-model.md) (each control is tied to a test), the SSRF guard for schema-fetch redirects, pin enforcement on cache hits, cache file hardening, end-to-end credential redaction at TRACE, and benchmarks. No independent security review has been done. |
| M7: docs and release | ✅ Done. Covers GoReleaser (mirroring the sibling providers), release and security workflows, a release smoke test (archive checksum, install through a filesystem mirror, apply, no-drift plan, destroy), `terralink docs` with generated Foo and Platform reference pages, an operations guide, a release guide, a changelog and versioned docs. The release-archive job (GoReleaser snapshot and smoke test) is green on GitHub. The GPG key and its secrets are configured, and the signing dry run (a manual run of the release workflow on `main` at `c650015`) passed on 2026-12-10. Signed releases `v0.1.0` and `v0.2.0` are listed on the Terraform Registry, and the SDK and adapter modules are tagged. External links are not checked. |
| M8: RC and GA | 🟡 Done to the extent possible locally. Covers the compatibility matrix (run locally on six Terraform versions and two Go versions; configured in CI for Linux, macOS and Windows), the soak test with injected faults, and the [readiness report](READINESS.md) with GA criteria. **Verdict: not production-ready.** CI runs on GitHub for every pull request and on pushes to main, nothing is released, and there has been no external review and no real Link in production. |
| Docs site and second implementation | ✅ Done locally. The documentation site was rebuilt as the product's home: a landing page, an introduction (what it is, why, concepts), task guides (installation, multiple Links, pinning and caching, importing), an authoring overview, a frameworks page, an any-language page, a CLI reference, project status, an FAQ and contributing. It has a logo, a theme and social metadata, and was checked in a browser. A second, independent implementation (`examples/python-link`, standard-library Python) was built from the specification alone. It passes the conformance suite and the canonical vectors, and it exposed four spec/implementation mismatches, now fixed with tests: an empty delete body, case-insensitive and trailing request data, the handshake ignoring `contract.link`, and wrong OpenAPI codes. Deployed to GitHub Pages by the docs workflow on `main` (2026-12-10). |

## Verified behaviours

| Behaviour | Evidence |
|---|---|
| CRUD, import, in-place update, replace-on-change, drift, remote deletion, plan-time validation | `internal/provider` `TestAccFooWidgetLifecycle` (real Terraform) |
| Data source | `TestAccFooWidgetLifecycle`, `TestAliasesTalkToTheirOwnServers` |
| Two aliases of one Link reach different servers; custom `tl` prefix | `internal/e2e` `TestAliasesTalkToTheirOwnServers` (real binary, concurrent processes) |
| Docs metadata appears in `providers schema -json` and hover descriptions | `TestAliasesTalkToTheirOwnServers`, `TestProviderSchemaIsStable` |
| Saved plan rejected after a contract change; nothing created | `internal/e2e` `TestSavedPlanRejectsContractChange` |
| Incompatible gateway produces an actionable error | `TestAccIncompatibleGateway` |
| Init failure exposes zero types | `TestAccInitFailureExposesNoTypes` |
| A resource used with another Link's provider configuration is rejected | `TestAccAliasForOtherLinkIsRejected` |
| Repeated `GetProviderSchema` calls return identical results | `TestProviderSchemaIsStable` |
| Cache hit makes zero network calls, even during a source outage | `internal/snapshot` `TestCacheHitMakesNoNetworkCalls` |
| Remote, local-file and cache edits after init do not change the snapshot | `TestRemoteChangeRequiresExplicitRefresh`, `TestLocalEditsAfterInitDoNotAffectSnapshot`, `TestCacheFileEditsAfterInitDoNotAffectSnapshot` |
| Remote change reaches new processes only through explicit refresh | `TestRemoteChangeRequiresExplicitRefresh` |
| Concurrent loads agree on one contract; cache not corrupted | `TestConcurrentLoadsAgree` |
| Offline and readonly modes fail clearly on a miss and work from the cache | `TestOfflineAndReadonlyModes`, e2e `TestOfflineWithCommittedCache` |
| Pin mismatch, link-id mismatch, partial failure, corrupt or tampered cache | `TestPinnedDigest`, `TestLinkIDMustMatchDocument`, `TestPartialFailurePublishesNothing`, `TestCorruptCache` |
| Schema-fetch credentials not forwarded cross-origin or cached | `TestSchemaFetchHeadersStayOnOrigin` |
| No runtime redirects or credential leaks; ambiguous creates not retried | `internal/client` tests |
| SDK: `ErrFrozen` after freeze, immutable views, deterministic export, contract checks, panics not leaked | `sdk/link`, `sdk/gateway` tests |
| Canonical digest independent of formatting; strict parsing | `sdk/schema` tests and fuzz targets (`FuzzParse` ran for 15 s locally with no failures) |
| Declarative state migration (rename and drop) with an empty plan after the upgrade | `TestAccDeclarativeStateUpgrade`. A mutation check confirmed it fails without the rename. |
| Prefix change through a `moved` block: no replacement, remote object untouched (Terraform ≥ 1.8) | e2e `TestPrefixChangeWithMovedBlock` |
| Nested single, list, set and map; list, set, map and object types; set reordering is not a diff; 27-digit numbers round-trip exactly; defaults of every kind; nested and collection validators; nested drift; import | `TestAccPlatformServiceFullSchema`, `TestAccPlatformServiceDefaults` |
| Deprecated attributes warn in Terraform | Manual run of `examples/platform-link/terraform` ("Attribute Deprecated") and `TestDeprecationText` |
| Two Links from one gateway mounted under a path prefix, with service-owned API-key auth | Manual run of `examples/platform-link/terraform` |
| Optimistic concurrency through private state | `examples/platform-link/platformlink` `TestOptimisticConcurrency` |
| JSON Schema matches the Go model and accepts every SDK-produced document | `sdk/schema` `TestJSONSchemaMatchesGoTypes`, `examples` `TestExampleDocumentsMatchJSONSchema` |
| Canonical JSON matches hand-written RFC 8785 vectors; lone surrogates rejected | `sdk/schema` `TestCanonicalVectors` |
| Async create, update and delete are polled to completion through Terraform | `TestAccAsyncOperations` |
| An async create that outlives `operation_timeout` is saved (tainted) from its partial state, and the next refresh resumes it | `TestAccAsyncTimeoutResumesOnRefresh` |
| A lost create response with a natural key: adopted through `lookup`, exactly one object created | `TestAccNaturalKeyRecovery` (fault injection) |
| A lost create response without idempotency or a natural key: sent exactly once, and the user is told to import | `TestAccAmbiguousCreateIsNotRetried` (fault injection) |
| An idempotent create is retried after a lost response, and the service deduplicates it; `Retry-After` on reads is honoured | `TestAccIdempotentCreateRetry`, `internal/client` `TestRetryAfterIsHonouredAndCapped` |
| An eventually consistent read within `read_after_write` is retried rather than dropping the resource | `TestAccReadAfterWrite`. A mutation check confirmed it fails without the setting. |
| Cancellation stops in-flight requests and backoff immediately, and is not retried | `internal/client` `TestCancellation*` |
| Mistyped request values are rejected as `invalid_argument` at the gateway | `sdk/link` `TestMistypedInputIsInvalidArgument` (found by the conformance suite) |
| Request field names are matched exactly; data after the body and contracts for another Link are rejected | `sdk/gateway` `TestStrictDecodingAndLinkCheck` (mutation-checked) |
| An empty success body (for example `204` on delete) is accepted | `internal/client` `TestEmptySuccessBody` (mutation-checked) |
| An independent implementation in another language conforms (17/17 checks) and reproduces the canonical digests (21 vectors, including depth and key surrogates) | `examples` `TestPythonGatewayConforms`, `TestPythonCanonicalVectors` (skipped without `python3`) |
| Foo, Platform and the test Ops gateways pass the conformance suite, and three deliberately broken gateways fail it | `sdk/conformance` tests, `cmd/terralink` `TestConformanceCommand` |
| The OpenAPI document matches the wire types and the gateway's routes, in both directions | `sdk/protocol` `TestOpenAPIMatchesTypes`, `sdk/gateway` `TestOpenAPIRoutesAreServed` |
| The fasthttp and Fiber v3 adapters pass conformance (Fiber mounted in a group with middleware), Link handlers can reach the framework context, and the body limit holds | `sdk/adapters/fasthttp`, `sdk/adapters/fiber` tests (`-race`) |
| net/http, chi, gorilla/mux, gin and Echo v5 mounts pass conformance behind the service's own API-key middleware, which also guards discovery | `sdk/adapters/examples` `TestFrameworkMounts`. A mutation check (gin mount without prefix stripping) fails it. |
| Observer events carry the outcome code for every request, including routing and validation errors | `sdk/observe` `ExampleFunc` |
| `terralink diff` classifies changes (breaking, warning, info) and flags breaking changes without a major version bump | `sdk/schema` `TestDiff` (27 cases), `cmd/terralink` `TestDiffCommand` |
| Write-only values reach the gateway on create and update, never appear in state, and a value-only change plans nothing (Terraform 1.11+) | `TestAccWriteOnly` |
| Terraform < 1.11 rejects configurations that set a write-only attribute, so nothing is stored | `TestAccWriteOnlyRejectedBefore111` (run on 1.10.5 and 1.6.6) |
| Resource identity is recorded and kept across updates, and import works by identity and by ID (Terraform 1.12+) | `TestAccResourceIdentity`. A mutation check confirmed the identity import path is exercised. |
| Identity is advertised only for immutable identity attributes; state without stored identity keeps working | `TestIdentityOnlyWhenImmutable`; the full acceptance suite on 1.10.5 and 1.6.6 (which found and now covers the vanished-resource path) |
| Gateways can read an object from its identity attributes alone | conformance check, which found two defects in the test Ops Link |
| A public schema source cannot redirect the fetch to loopback, private, link-local or CGNAT addresses; the check is on the dialled address | `internal/source` `TestRedirectFromPublicToPrivateIsRefused`, `TestIsPublic`. A mutation check confirmed it fails without the guard. |
| A pinned Link cannot be swapped by a consistently rewritten `.terralink.cache` (document and digest changed together), online or offline | `TestPinHoldsAgainstConsistentlyRewrittenCache`. A mutation check confirmed it fails without the check. |
| The cache reader rejects FIFOs without blocking and rejects oversized or unknown-format files; the writer refuses symlinks | `internal/cache` tests |
| Runtime and schema-fetch tokens never appear in TerraLink's TRACE log lines, command output, state or the cache, including when authentication fails | e2e `TestCredentialsAreNeverLoggedOrStored` |
| Oversized gateway responses are rejected | `internal/client` `TestOversizedResponseIsRejected` |
| Release archives for 9 os/arch targets with `SHA256SUMS` and the Registry manifest. The darwin/arm64 archive installs like `terraform init` (checksums in the lock file) and applies, plans clean and destroys | `goreleaser release --snapshot` and `scripts/release-smoke.sh` (local run); the release-archive CI job (linux/amd64 in CI) passed on `main` (2026-12-10) |
| No known vulnerabilities in reachable code in any module, using Go 1.27.5 | `govulncheck`. A local run with Go 1.27.4 (DB of 2026-12-04) found 11 issues, all fixed by dependency upgrades and the toolchain pin. The toolchain was later raised to Go 1.27.5 for standard-library fixes, and the security workflow passed on `main` with it (2026-12-11). |
| Startup log lines (frozen Links and their digests) appear at `TF_LOG_PROVIDER=INFO` | `internal/plog` `TestRecordsParseLikeGoPlugin` and a manual Terraform run. They only appeared at DEBUG before the fix. |
| Generated reference pages match the example definitions; escaping, prefix rewriting and identity rules | `examples` `TestGeneratedReferencePagesAreCurrent`, `sdk/docgen` tests, `cmd/terralink` `TestDocsCommand` |
| `terralink validate` checks example HCL against the schema (syntax, unknown, read-only and missing required arguments) | `cmd/terralink` `TestValidateChecksExamples`, CI step on the example definitions |
| 20 minutes of create, update, scale and destroy through Terraform, with 2,334 injected faults: no duplicates, no lost objects, no drift, no goroutine growth | e2e `TestSoak` (local run; see [READINESS.md](READINESS.md)) |
| Registry install: `terraform init` from an empty directory installs `v0.2.0` (`~> 0.2`) and `v0.1.0` (`0.1.0`), both signed; `go install …/cmd/terralink@v0.2.0` prints `terralink v0.2.0`; the SDK and adapter modules resolve on the Go module proxy | Post-release check on 2026-12-15 (Terraform 1.17.0, linux/amd64); [READINESS.md](READINESS.md), criteria 8 and 9 |
| Example walkthrough (apply, import, wrong token, destroy) | Manual run recorded in `examples/foo-link/README.md` |

### Compatibility actually run

| Environment | Result |
|---|---|
| macOS, Go 1.27.2, Terraform **1.17.0** | All unit, acceptance and e2e tests pass (`-race`) |
| macOS, Terraform **1.6.6, 1.8.5, 1.10.5, 1.11.4, 1.12.2** | Acceptance and e2e tests pass. Gated tests skip below their version: `moved` needs 1.8, write-only 1.11, identity 1.12. Each gated feature ran on its first supported version. |
| macOS, Go **1.26.9** (minimum) | Unit tests of all five modules pass |
| Linux, Terraform 1.6.*, 1.8.*, 1.10.*, 1.11.*, 1.12.*, 1.17.* | Acceptance job runs in CI on all six versions. It passed on `main` (2026-12-10). |
| Windows, Terraform **1.17.0** | Acceptance job runs in CI and blocks the build on failure. It passed on `main` (2026-12-10). No local Windows run is recorded. |
| OpenTofu | Not tested |

### Benchmarks (macOS, Apple M1 Max, Go 1.27.2; indicative only)

| Benchmark | Result |
|---|---|
| Provider startup (load a file source, verify, build schemas): 1 type × 10 attrs / 50 × 30 / 200 × 50 | 0.14 ms / 8.5 ms / 47 ms per process |
| Definition parse and digest: 1 KiB / 167 KiB / 1 MiB | ~33 MB/s; 47 µs / 5.3 ms / 33 ms |
| Gateway dispatch overhead for a resource read (excluding the handler) | ~10 µs, 126 allocations |

These are run once per CI build (`-benchtime 1x`) so they keep compiling. CI does not track them for regressions.

## Known gaps and risks

- Windows behaviour (file locking, atomic rename) is covered only by the CI acceptance job, which fails CI when it breaks. It has not been checked by hand on Windows.
- A prefix mismatch with `required_providers` is reported by Terraform before the provider is contacted, so the guidance can only live in the documentation.
- Removing a Link type while state still references it is a hard Terraform error. Mitigations are `removed` tombstones and documentation.
- The provider address is `aurimasniekis/terralink`. The GPG key and its secrets are configured, and the signing dry run passed on 2026-12-10. v0.1.0 is the first signed release (2026-12-11). v0.2.0 changes the contract digest (every digest changes once) and adds `keep_prior`, `detach_on_delete` and the `contract_violation` error code.
