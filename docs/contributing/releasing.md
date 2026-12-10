# Releasing

The repository ships four kinds of artifact, each versioned on its own:

| Artifact | Tag | Built by |
|---|---|---|
| Provider (`aurimasniekis/terralink`) | `vX.Y.Z` | `.github/workflows/release.yml` (GoReleaser, signed) |
| `terralink` CLI | the provider tag | `go install github.com/aurimasniekis/terraform-provider-terralink/cmd/terralink@vX.Y.Z` |
| Go SDK module | `sdk/vX.Y.Z` | the Go module proxy |
| Adapter modules | `sdk/adapters/<name>/vX.Y.Z` | the Go module proxy |

## One-time setup (repository owner)

1. Create a GPG signing key. Add the armored private key and its passphrase as the `GPG_PRIVATE_KEY` and `PASSPHRASE` repository secrets.
2. Add the public key to the `aurimasniekis` namespace in the Terraform Registry, then publish the provider from the GitHub repository.
3. Set GitHub Pages to deploy from GitHub Actions.

## Checking a release locally

```sh
goreleaser release --snapshot --clean --skip=sign   # every os/arch archive, SHA256SUMS, manifest
scripts/release-smoke.sh                            # installs the local archive like `terraform init` and runs apply/destroy
```

CI runs both on every push (the `release-snapshot` job).

## Releasing the provider

1. Make sure `main` is green, including the `security` workflow.
2. Move the `Unreleased` entries in `CHANGELOG.md` under the new version.
3. Tag and push: `git tag vX.Y.Z && git push origin vX.Y.Z`.
4. The release workflow tests, scans, builds, signs and runs the smoke test on the release archive. It creates a **draft** GitHub release.
5. Review the draft (archives, `SHA256SUMS`, `.sig`, `manifest.json`) and publish it. The Registry picks it up.
6. Add the tag to `docs/versions.json` on `main`. The docs workflow then builds an archived copy of that version's docs under `v/<tag>/`.

## Releasing the SDK

1. Tag the SDK: `git tag sdk/vX.Y.Z && git push origin sdk/vX.Y.Z`.
2. In each adapter module, remove the `replace` directive, require the new SDK version, and run `GOWORK=off go mod tidy`. Commit, then tag `sdk/adapters/<name>/vX.Y.Z`.

## Compatibility promises

- **Protocol v1** changes only in backward-compatible ways: new optional fields and new operations that gateways may decline with `unsupported`. Anything else is protocol v2, and the provider will then speak both.
- **Definition format `terralink.schema/v1`** follows the same rule. The digest algorithm never changes within v1.
- **Provider and SDK** follow semantic versioning from 1.0.0. Before 1.0.0, minor versions may break, and the changelog says how.
