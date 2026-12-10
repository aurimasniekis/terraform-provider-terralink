# Platform Link

Deploys services on the platform.

| | |
|---|---|
| Link ID | `platform` |
| Version | 1.0.0 |
| Contract digest | `sha256:e2bd5b3d85ee79b9268a0c0891714cb03a87ddae775108faa860ea4df7507a97` |
| Protocol | 1 |

## Setup

Declare where the definition comes from in `terralink.hcl`, then configure one provider block per server. The provider's local name must match the prefix (`terralink`).

```hcl
# terralink.hcl
terralink {
  version = 1
  prefix  = "terralink"
}

link "platform" {
  source = "<schema URL or path>"
  digest = "<pin the digest above for production>"
}
```

```hcl
terraform {
  required_providers {
    terralink = { source = "aurimasniekis/terralink" }
  }
}

provider "terralink" {
  link     = "platform"
  endpoint = "https://<your service>"
}
```

### Authentication

Send `X-Api-Key: <key>` in the provider block `headers`. The reference gateway reads the expected key from `PLATFORM_API_KEY`.

## Resources

- [`terralink_platform_service`](resources/service.md): A deployed service on the platform.

## Data sources

- [`terralink_platform_service`](data-sources/service.md): Looks up a service by name.

