# Project status

::: danger Not production-ready
TerraLink is an **early 0.x release for evaluation and pilots**. The engineering work is complete and verified locally and in CI, and `v0.2.0` is the current release, but the project has not been reviewed independently or run in production. Use it for evaluation and pilots, with pinned definitions and a committed `.terralink.cache`.
:::

This page summarises the [readiness report](https://github.com/aurimasniekis/terraform-provider-terralink/blob/main/READINESS.md). The report has the full evidence for each criterion, and it is updated whenever a criterion changes.

## What is verified

- **Every design guarantee has a named, passing test.** The guarantees include: a frozen snapshot, cache hits without network access, pins checked on every cache hit, saved plans rejected after a contract change, partial initialisation exposing no types, and credentials never logged or stored. Key tests were mutation-checked: they fail when the protection is removed.
- **CI on Linux, macOS and Windows.** The CI workflow passed on `main` (2026-12-10) on all three systems, with unit tests on each and acceptance tests on Terraform 1.17 (plus the full six-version matrix on Linux).
- **Published docs.** The documentation site is deployed to GitHub Pages by the docs workflow on `main` (2026-12-10).
- **Real Terraform.** The acceptance and end-to-end suites pass on Terraform 1.6.6, 1.8.5, 1.10.5, 1.11.4, 1.12.2 and 1.17.0. Write-only attributes were exercised on 1.11 and resource identity on 1.12, the first versions with those features.
- **Soak test.** A 20-minute run through Terraform made 50,352 gateway requests with 2,334 injected failures (unavailable, rate-limited and lost responses). It produced no duplicate or lost objects, no drift and no leaks.
- **Security.** A [threat model](../architecture/threat-model.md) ties every control to a test. `govulncheck` reports no reachable vulnerabilities in any module, and the security workflow passed on `main` with Go 1.27.5 (2026-12-11).
- **Open protocol.** An independent Python implementation, built from the specification alone, passes the same conformance suite as the Go SDK.
- **Release pipeline.** Release archives are built, installed the way `terraform init` installs them, and applied, by a smoke test.
- **Registry.** `v0.1.0` and `v0.2.0` are signed and listed on the Terraform Registry. `terraform init` installs both from an empty directory (checked 2026-12-15), and `go install` of `cmd/terralink@v0.2.0` works.

## What is still open

| Criterion | Status |
|---|---|
| Independent security review | Not done |
| Outside review of protocol v1 and `terralink.schema/v1` before 1.0 | Not done |
| A real (non-example) Link in production | Not yet |

## Road to 1.0

1. **`v0.1.0`** (done, 2026-12-11). The first signed release, with the SDK tagged `sdk/v0.1.0` and the adapter modules tagged `v0.1.0`.
2. **`v0.2.0`** (2026-12-11). `keep_prior`, `detach_on_delete`, the `contract_violation` error code and a documentation-free contract digest. Every digest changes once: see [Upgrading](../guide/upgrading.md).
3. **Pilot.** At least one real service Link used by a real team. Feedback on the protocol and schema format.
4. **Review.** An independent security review of the provider and protocol.
5. **`v1.0.0`.** Protocol v1 and `terralink.schema/v1` declared stable, with compatibility guarantees from then on.

## Known limitations

These are by design and documented:

- A Link type removed while state still references it is a hard Terraform error. Links mark types `removed` (tombstones) instead. See [Evolving a Link](../authoring/evolving.md).
- A prefix that does not match the `required_providers` local name is reported by Terraform before the provider runs, so the message cannot mention TerraLink. See [Troubleshooting](../guide/troubleshooting.md).
- `sensitive` values are stored in state, as with every provider. Use `write_only` attributes (Terraform 1.11 and later) where possible.
- Behind an HTTP proxy, the protection against redirects to internal addresses cannot see the final destination.
- OpenTofu is untested.

## Versioning

Before 1.0, minor versions may change the protocol, the schema format or the provider configuration. The [changelog](https://github.com/aurimasniekis/terraform-provider-terralink/blob/main/CHANGELOG.md) will call out every such change. Link contracts are independent of provider versions: upgrading the provider never changes which contract a project uses.
