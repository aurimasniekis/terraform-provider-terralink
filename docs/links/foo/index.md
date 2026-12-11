# Foo Link

Manages widgets in the Foo service.

| | |
|---|---|
| Link ID | `foo` |
| Version | 1.0.0 |
| Contract digest | `sha256:ed7550c47c2758e78bd6b385358f236efc57eda65f96a877a84fc030d4a5cfa4` |
| Protocol | 1 |

## Setup

Declare where the definition comes from in `terralink.hcl`, then configure one provider block per server. The provider's local name must match the prefix (`tl`).

```hcl
# terralink.hcl
terralink {
  version = 1
  prefix  = "tl"
}

link "foo" {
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
  link     = "foo"
  endpoint = "https://<your service>"
}
```

### Authentication

Send `Authorization: Bearer <token>` in the provider block `headers`. The reference gateway reads the expected token from `FOO_API_TOKEN`.

## Resources

- [`tl_foo_widget`](resources/widget.md): A Foo widget.

## Data sources

- [`tl_foo_widget`](data-sources/widget.md): Looks up a Foo widget by ID.

