# Quick start

This walkthrough runs Foo Link, the reference Link, locally and manages a widget with Terraform. It takes about five minutes.

::: warning Pre-release
The provider address is `aurimasniekis/terralink`, but no release has been published to the registry yet. Until then, install a local build with a Terraform `dev_overrides` configuration, as shown below.
:::

**You need:** Go 1.26+, Terraform 1.6+ (verified with 1.17.0), and a clone of the repository.

## 1. Build the provider

From the repository root:

```sh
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

## 2. Start Foo Link

```sh
FOO_API_TOKEN=dev-token go run ./examples/foo-link/cmd/foo-gateway
```

The gateway listens on `127.0.0.1:8080` and requires `Authorization: Bearer dev-token` for lifecycle calls. That check is the gateway's own middleware; Terralink has no authentication of its own.

## 3. Declare the definitions

In a new directory, create `terralink.hcl`:

```hcl
link "foo" {
  source = "http://127.0.0.1:8080/terralink/v1/links/foo/schema"
}
```

## 4. Write Terraform

Create `main.tf` in the same directory:

```hcl
terraform {
  required_providers {
    terralink = { source = "aurimasniekis/terralink" }
  }
}

variable "foo_api_token" {
  type      = string
  sensitive = true
}

provider "terralink" {
  endpoint = "http://127.0.0.1:8080"
  headers  = { Authorization = "Bearer ${var.foo_api_token}" }
}

resource "terralink_foo_widget" "example" {
  name   = "example"
  region = "eu-west"
}
```

## 5. Apply

With `dev_overrides`, skip `terraform init`:

```sh
export TF_VAR_foo_api_token=dev-token
terraform apply
```

The plan shows a typed resource: `id`, `created_at` and `token` are known after apply, `size` takes its default of `1`, and `terralink_contract` shows the Foo Link contract digest. Terralink also warns that the Link is not pinned and shows the digest to pin.

Then:

- Run `terraform plan` again. It reports *No changes*. The definitions came from `.terralink.cache`, and no schema request was made.
- Change `region` to `us-east` and plan. The widget will be **replaced**, because the Link declares `region` as replace-on-change.
- Set `name = "Not Valid"`. Terraform rejects it at plan time from the Link's validators, without calling the service.

## Next steps

- **Make it reproducible:** pin the digest in `terralink.hcl` and commit `.terralink.cache`. See [Pinning, caching and upgrades](./contracts.md).
- **Use more than one server or Link:** see [Multiple Links and servers](./multiple-links.md). The [Foo Link example](https://github.com/aurimasniekis/terraform-provider-terralink/tree/main/examples/foo-link) also shows static definitions, a custom `tl_` prefix and two servers.
- **Bring in existing objects:** see [Importing existing objects](./importing.md).
- **Understand the model:** see [Core concepts](../introduction/concepts.md).
- **Offer your own service as a Link:** see [Building a Link](../authoring/index.md).
