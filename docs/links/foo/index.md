# Foo Link

Manages widgets in the Foo service.

| | |
|---|---|
| Link ID | `foo` |
| Version | 1.0.0 |
| Contract digest | `sha256:3235198a02eee238a4af8a80afa42df1e35c4bc2407fd70a7bb59df7da095231` |
| Protocol | 1 |

## Setup

Declare where the definition comes from in `terralink.hcl`, then configure one provider block per server. The provider's local name must match the prefix (`terralink`).

```hcl
# terralink.hcl
terralink {
  version = 1
  prefix  = "terralink"
}

link "foo" {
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
  link     = "foo"
  endpoint = "https://<your service>"
}
```

### Authentication

Send `Authorization: Bearer <token>` in the provider block `headers`. The reference gateway reads the expected token from `FOO_API_TOKEN`.

## Resources

- [`terralink_foo_widget`](resources/widget.md): A Foo widget.

## Data sources

- [`terralink_foo_widget`](data-sources/widget.md): Looks up a Foo widget by ID.

