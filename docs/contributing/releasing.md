# Releasing

The repository ships four kinds of artifact, each versioned on its own:

| Artifact | Tag | Built by |
|---|---|---|
| Provider (`aurimasniekis/terralink`) | `vX.Y.Z` | `.github/workflows/release.yml` (GoReleaser, signed) |
| `terralink` CLI | the provider tag | `go install github.com/aurimasniekis/terraform-provider-terralink/cmd/terralink@vX.Y.Z` |
| Go SDK module | `sdk/vX.Y.Z` | the Go module proxy |
| Adapter modules | `sdk/adapters/<name>/vX.Y.Z` | the Go module proxy |

## One-time setup (done)

These were completed before the first release and need no repeating:

- The GPG signing key exists, and its armored private key and passphrase are stored as the `GPG_PRIVATE_KEY` and `PASSPHRASE` repository secrets.
- The public key is registered in the `aurimasniekis` namespace in the Terraform Registry.
- GitHub Pages deploys from GitHub Actions.

Still to do once, at the first release: [add the provider in the Registry](#_6-first-release-only-add-the-provider-in-the-registry).

## Checking a release locally

```sh
# An sdk/* tag can sit on HEAD (the SDK is tagged on the release commit). Name the provider tag
# the snapshot should be based on, or GoReleaser takes the sdk/* tag as the current tag and fails.
export GORELEASER_CURRENT_TAG=$(git describe --tags --abbrev=0 --match 'v*' 2>/dev/null || echo v0.0.0)
goreleaser release --snapshot --clean --skip=sign   # every os/arch archive, SHA256SUMS, manifest
scripts/release-smoke.sh                            # installs the local archive like `terraform init` and runs apply/destroy
```

CI runs both on every push (the `release-snapshot` job, which sets `GORELEASER_CURRENT_TAG` the same way).

## Release runbook

Follow the steps in order. Every release uses the same steps, except the first-time-only one. The examples below use `vX.Y.Z`, for instance `v0.2.0`.

::: warning Tags are never moved or deleted
Once pushed, a tag is permanent: the Go module proxy and the Registry cache it. If a release turns out broken, do not retag. Fix forward and release the next patch version (for example `v0.2.1`).
:::

### 1. Pre-tag checklist

- `main` is green, including the `security` workflow, the Windows acceptance job and the macOS jobs. If a macOS job fails for a reason unrelated to the change, re-run it until it is green; do not tag on a red run.
- The signing dry run passes on `main`: in the Actions tab, run the `release` workflow manually on `main` (`workflow_dispatch`). Its `signing-dry-run` job imports the key, builds a snapshot, signs the checksums and verifies the signature, without publishing anything. Repeat it if the release configuration or the signing secrets changed since it last passed.
- `goreleaser check` passes, and the local snapshot and smoke test above succeed.
- The `Unreleased` entries in `CHANGELOG.md` are moved under the new version, with its date and the compare links at the bottom.
- `docs/guide/upgrading.md` has a section for the upgrade if it needs any user action (a changed digest, a new minimum provider version, a changed error code).
- The docs build passes (`pnpm --dir docs build`).

### 2. Tag the SDK

Once the release pull request (the changelog, the upgrade guide and the version records) is merged, tag its commit on `origin/main`, not whatever the local checkout points at:

```sh
git fetch origin
git tag -a sdk/vX.Y.Z origin/main -m "SDK vX.Y.Z"
git push origin sdk/vX.Y.Z
```

The tag is picked up by the Go module proxy; no build runs. Verify that it resolves before continuing:

```sh
GOWORK=off GOFLAGS=-mod=mod go list -m github.com/aurimasniekis/terraform-provider-terralink/sdk@vX.Y.Z
```

### 3. Switch the modules to the tagged SDK

Open a pull request that, in the root module and in each adapter module (`sdk/adapters/fasthttp`, `sdk/adapters/fiber`, `sdk/adapters/examples`):

- removes the `replace` directive for the SDK if there is one (in the root module this is the dev-cycle `replace … => ./sdk` that keeps `GOWORK=off` builds working between releases; the adapter modules normally have none),
- requires `github.com/aurimasniekis/terraform-provider-terralink/sdk vX.Y.Z` (the root module and all three adapter modules, including when the previous release's version is still required),
- runs `GOWORK=off go mod tidy`.

Check the result with `GOWORK=off go build ./...` in the root module and in each of the three adapter modules.

Merge it once CI is green. Only `go.mod` and `go.sum` files change in this pull request.

::: danger Keep `sdk/` unchanged
Nothing under `sdk/` may change between the SDK tag and the provider tag. GoReleaser builds the release binary with `GOWORK=off` from the root module alone, so it uses the tagged SDK from `go.mod`, the same SDK `go install …@vX.Y.Z` users get. The `go.work` workspace plays no part in the release build. Freezing `sdk/` keeps the tag and the code the release is built from identical. If `sdk/` must change, tag a new SDK version and repeat from step 2.
:::

### 4. Tag the provider and the adapters

Before tagging, check the merge commit of the pull request from step 3:

- CI is green on the merge commit.
- `git diff sdk/vX.Y.Z <merge-commit> -- sdk/` prints nothing.
- `GOFLAGS=-mod=mod go install github.com/aurimasniekis/terraform-provider-terralink/cmd/terralink@<merge-commit>` works from an empty directory.

Then tag the merge commit:

```sh
git tag vX.Y.Z <merge-commit>
git tag sdk/adapters/fasthttp/vX.Y.Z <merge-commit>
git tag sdk/adapters/fiber/vX.Y.Z <merge-commit>
git push origin vX.Y.Z sdk/adapters/fasthttp/vX.Y.Z sdk/adapters/fiber/vX.Y.Z
```

GoReleaser ignores the `sdk/*` tags (`git.ignore_tags` in `.goreleaser.yml`), and the release workflow pins the version to the tag that started it, so the three tags on one commit cannot confuse the build.

The `examples` module is sample code and is not tagged. The adapter tags need no build; the `vX.Y.Z` tag starts the release workflow, which tests, scans, builds, signs and runs the smoke test on the release archive, then creates a **draft** GitHub release.

### 5. Review and publish the draft

Check that the draft has the archives for every os/arch, `SHA256SUMS`, `SHA256SUMS.sig` and `manifest.json`, and that the notes match the changelog. Publish it.

### 6. First release only: add the provider in the Registry

In the Terraform Registry UI, choose **Publish → Provider**, pick the `aurimasniekis` namespace and this GitHub repository. The Registry reads the published release and its signature. Later releases are picked up automatically.

Do this after step 5: the Registry needs a published, signed release to ingest.

### 7. Add the tag to the docs versions

Add the tag to `docs/versions.json` on `main` (through a pull request). The docs workflow then builds an archived copy of that version's docs under `v/<tag>/`.

### 8. Post-release verification

- The Registry lists `vX.Y.Z` for `aurimasniekis/terralink`, and a fresh directory with `required_providers` pinned to it runs `terraform init` successfully, which shows the provider as signed by a key (the install line ends with the key ID).
- `go install github.com/aurimasniekis/terraform-provider-terralink/cmd/terralink@vX.Y.Z` works and `terralink version` prints `vX.Y.Z`.
- The SDK and adapter versions resolve on the Go module proxy (`go list -m <module>@vX.Y.Z`).
- The docs site shows the new version in its version menu.

### 9. Restore the dev-cycle replace

After the release, open a pull request that adds back the dev-cycle directive to the root `go.mod` (only the root module; the adapters keep requiring the tagged SDK), in the place step 3 removed it:

```
replace github.com/aurimasniekis/terraform-provider-terralink/sdk => ./sdk
```

Then run `GOWORK=off go mod tidy` and merge it once CI is green. With the replace back, `GOWORK=off` builds of the root module use the local `sdk/` during development again. If the next change does not need an untagged SDK change, this can wait: re-add the replace in the first pull request that changes `sdk/` and needs the provider to build against it.

## Version strings

A release build gets its version from the GoReleaser ldflags, and a `go install ...@vX.Y.Z` build reports the module version. A plain `go build` in a git checkout reports the VCS pseudo-version (commit and dirty state) instead of `dev`, so a local build can be told apart from a release.

## Compatibility promises

- **Protocol v1** changes only in backward-compatible ways: new optional fields and new operations that gateways may decline with `unsupported`. Anything else is protocol v2, and the provider will then speak both.
- **Definition format `terralink.schema/v1`** follows the same rule. The digest algorithm, including which members count as documentation ([ADR 0013](../architecture/adr/0013-digest-excludes-docs.md)), never changes within v1 from 0.2.0 on.
- **Provider and SDK** follow semantic versioning from 1.0.0. Before 1.0.0, minor versions may break, and the changelog says how.
