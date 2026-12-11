# Platform Link

Deploys services on the platform.

| | |
|---|---|
| Link ID | `platform` |
| Version | 1.0.0 |
| Contract digest | `sha256:3f2c9d535eb6971fab4ffbaf1a9443b69d36dfe9961ee18ee1eff1461167a12d` |
| Protocol | 1 |

## Setup

Declare where the definition comes from in `terralink.hcl`, then configure one provider block per server. The provider's local name must match the prefix (`tl`).

```hcl
# terralink.hcl
terralink {
  version = 1
  prefix  = "tl"
}

link "platform" {
  source = "<schema URL or path>"
  digest = "<pin the digest above for production>"
}
```

```hcl
terraform {
  required_providers {
    tl = { source = "aurimasniekis/terralink" }
  }
}

provider "tl" {
  link     = "platform"
  endpoint = "https://<your service>"
}
```

### Authentication

Send `X-Api-Key: <key>` in the provider block `headers`. The reference gateway reads the expected key from `PLATFORM_API_KEY`.

## Resources

- [`tl_platform_service`](resources/service.md): A deployed service on the platform.

## Data sources

- [`tl_platform_service`](data-sources/service.md): Looks up a service by name.

