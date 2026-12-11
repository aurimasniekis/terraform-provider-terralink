# Installation

TerraLink is a normal Terraform provider. Terraform users install the provider and nothing else. The `terralink` command-line tool is only for Link authors and CI.

## Requirements

| | Supported | Tested |
|---|---|---|
| Terraform | 1.6 or later | 1.6.6, 1.8.5, 1.10.5, 1.11.4, 1.12.2, 1.17.0 |
| Release builds | Linux (amd64, arm64, armv7); macOS, Windows and FreeBSD (amd64, arm64) | macOS (arm64) locally. Linux, macOS and Windows in CI. |
| OpenTofu | Not supported yet | Untested |

Some features need a newer Terraform. Without one, everything else still works:

| Feature | Terraform |
|---|---|
| `moved` blocks between type names, for example after changing the prefix | 1.8 |
| [Write-only attributes](../authoring/schema.md#write-only-attributes) | 1.11 |
| [Import by resource identity](./importing.md#import-by-identity) | 1.12 |

## From the Terraform Registry

Declare the provider as usual. Remember that the local name must equal your [type prefix](../introduction/concepts.md#type-prefix):

```hcl
terraform {
  required_providers {
    tl = {
      source  = "aurimasniekis/terralink"
      version = "~> 0.1"
    }
  }
}
```

`terraform init` downloads the provider, checks its signature and records it in `.terraform.lock.hcl`.

::: warning Early 0.x release
TerraLink is an early 0.x release for evaluation and pilots, not production-ready. Before 1.0, a minor version may change the protocol, the schema format or the provider configuration, so `~> 0.1` can take such a change. Pin an exact version for anything you depend on. See the [project status](../project/status.md).
:::

## Building from source / local mirror

Use these to try an unreleased change, or when you cannot reach the Registry.

### Development override (fastest)

Build the provider from a clone of the repository and tell Terraform to use that binary. This requires Go 1.26 or later.

```sh
git clone https://github.com/aurimasniekis/terraform-provider-terralink
cd terraform-provider-terralink
go build -o "$PWD/bin/terraform-provider-terralink" .

cat > "$PWD/bin/terraformrc" <<EOF
provider_installation {
  dev_overrides {
    "aurimasniekis/terralink" = "$PWD/bin"
  }
  direct {}
}
EOF
export TF_CLI_CONFIG_FILE="$PWD/bin/terraformrc"
```

With a development override, skip `terraform init` for this provider. Terraform prints a warning on every command to remind you that the override is active.

### Release archive in a filesystem mirror

This is the same layout Terraform uses for air-gapped installs, and the one the release smoke test uses. Build the release archives with [GoReleaser](https://goreleaser.com), or take them from a release, then put the zip in a mirror directory:

```sh
goreleaser release --snapshot --clean --skip=sign
mkdir -p mirror/registry.terraform.io/aurimasniekis/terralink
cp dist/terraform-provider-terralink_*_$(go env GOOS)_$(go env GOARCH).zip \
   mirror/registry.terraform.io/aurimasniekis/terralink/
```

```hcl
# CLI configuration (TF_CLI_CONFIG_FILE or ~/.terraformrc)
provider_installation {
  filesystem_mirror {
    path    = "/absolute/path/to/mirror"
    include = ["registry.terraform.io/aurimasniekis/terralink"]
  }
  direct {
    exclude = ["registry.terraform.io/aurimasniekis/terralink"]
  }
}
```

Then pin the exact version in `required_providers` and run `terraform init` as normal. The lock file records the archive's checksum.

Two things look different from a Registry install:

- `terraform init` reports the provider as `(unauthenticated)`. Terraform can only verify the signature of packages that come from a registry, so it shows that for every filesystem mirror. The archive's checksum is still recorded in `.terraform.lock.hcl`.
- The lock file holds checksums for the local platform only. To let other platforms (a CI runner, a colleague's laptop) use the same lock file, add their checksums:

  ```sh
  terraform providers lock -fs-mirror=/absolute/path/to/mirror \
    -platform=linux_amd64 -platform=darwin_arm64
  ```

  Put an archive for each of those platforms in the mirror first.

## Private mirrors and air-gapped networks

The provider is a single static binary and fetches nothing at install time. In a restricted network:

1. Mirror the provider like any other: `terraform providers mirror`, a network mirror, or Terraform Enterprise's private registry.
2. Commit `.terralink.cache`, so provider processes never need to reach the Link definitions' sources. With `TERRALINK_OFFLINE=1` they never try. See [Pinning, caching and upgrades](./contracts.md#offline-and-air-gapped-runs).
3. The runtime `endpoint` in each provider block must still be reachable from wherever Terraform runs, because that is where the resources are managed.

## The author tooling

Link authors and CI pipelines use the `terralink` command to validate definitions, compare versions, generate documentation and run the conformance suite. Terraform users never need it.

```sh
go install github.com/aurimasniekis/terraform-provider-terralink/cmd/terralink@latest
```

See the [CLI reference](../reference/cli.md).
