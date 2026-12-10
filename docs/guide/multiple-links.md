# Multiple Links and servers

One project often needs several Links, or one Link in several places: a regional deployment, a staging and a production server, or two tenants. Terralink handles both with ordinary Terraform provider aliases.

**Rule:** each provider configuration serves exactly **one** Link, at one endpoint, with one set of credentials.

## Several Links

Declare every Link in `terralink.hcl`:

```hcl
terralink {
  version = 1
  prefix  = "tl"
}

link "foo" {
  source = "https://foo.example.com/terralink/v1/links/foo/schema"
  digest = "sha256:3235198a02eee238a4af8a80afa42df1e35c4bc2407fd70a7bb59df7da095231"
}

link "platform" {
  source = "./schemas/platform.schema.json"
}
```

Then add one provider configuration per Link. The `link` argument says which Link each one serves:

```hcl
terraform {
  required_providers {
    tl = { source = "aurimasniekis/terralink" }
  }
}

provider "tl" {
  alias    = "foo"
  link     = "foo"
  endpoint = "https://foo.example.com"
  headers  = { Authorization = "Bearer ${var.foo_token}" }
}

provider "tl" {
  alias    = "platform"
  link     = "platform"
  endpoint = "https://platform.internal.example.com/terraform"
  headers  = { "X-Api-Key" = var.platform_api_key }
}

resource "tl_foo_widget" "api" {
  provider = tl.foo
  name     = "api"
  region   = "eu-west"
}

resource "tl_platform_service" "checkout" {
  provider = tl.platform
  name     = "checkout"
  # ...
}
```

Each Link authenticates in its own way. Terralink just sends the headers you give each provider configuration.

::: tip When `link` can be omitted
If `terralink.hcl` declares exactly one Link, `link` may be left out and every provider configuration serves that Link. With several Links, `link` is required. A configuration without it fails with *Missing link* and lists the declared Links.
:::

## The same Link on several servers

Use one alias per server. They share the definition, and therefore the contract, but each talks to its own endpoint:

```hcl
provider "tl" {
  alias    = "foo_eu"
  link     = "foo"
  endpoint = "https://foo-eu.example.com"
  headers  = { Authorization = "Bearer ${var.foo_eu_token}" }
}

provider "tl" {
  alias    = "foo_us"
  link     = "foo"
  endpoint = "https://foo-us.example.com"
  headers  = { Authorization = "Bearer ${var.foo_us_token}" }
}

resource "tl_foo_widget" "eu" {
  provider = tl.foo_eu
  name     = "api"
  region   = "eu-west"
}

resource "tl_foo_widget" "us" {
  provider = tl.foo_us
  name     = "api"
  region   = "us-east"
}
```

Every server must serve the contract your project uses. If one has not been upgraded yet, or has moved ahead and dropped the old contract, its handshake fails with `incompatible_contract`, naming the Link, version and digest. Nothing is changed on that server. See [Pinning, caching and upgrades](./contracts.md#adopting-a-new-link-version).

## In modules

Modules receive provider configurations through `providers`, as with any provider:

```hcl
module "eu" {
  source    = "./widgets"
  providers = { tl = tl.foo_eu }
}

module "us" {
  source    = "./widgets"
  providers = { tl = tl.foo_us }
}
```

Inside the module, declare the provider with the same local name and source:

```hcl
terraform {
  required_providers {
    tl = { source = "aurimasniekis/terralink" }
  }
}
```

The module uses the root module's `terralink.hcl`, because the provider reads it from Terraform's working directory. Modules do not have their own.

## Mixing up configurations

A resource whose Link does not match its provider configuration fails with a clear error before any request is sent. An example is a `tl_platform_service` that uses `provider = tl.foo`:

```text
Error: Resource uses a provider configuration for another Link

tl_platform_service belongs to Platform Link (link "platform"), but its
provider configuration is set up for link "foo". Add a provider block with
link = "platform" and select it with the provider meta-argument, for example
provider = tl.<alias>.
```

See [Troubleshooting](./troubleshooting.md) for this and other errors.
