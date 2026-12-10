# Foo Link example

Foo Link is the reference Link. It manages **widgets** with:

- create, read, update, delete and import
- a computed, stable `id` and `created_at`
- a sensitive computed `token`
- `region`, which forces replacement when it changes
- a `size` with a default and a range validator
- a `tags` map
- a `terralink_foo_widget` data source

| Path | What it is |
|---|---|
| `foolink/` | The Link: schema with documentation, plus handlers backed by an **in-memory** store |
| `cmd/foo-gateway/` | An HTTP gateway with the service's own bearer-token middleware |
| `cmd/foo-export/` | Writes the schema document as a static file |
| `schemas/foo.schema.json` | The exported schema (`foo-export` output) |
| `terraform/gateway-hosted/` | Definitions fetched from the gateway; default `terralink_` prefix |
| `terraform/static/` | Definitions from the checked-in file; `tl_` prefix; two servers via aliases |

> [!WARNING]
> Reference implementation only. Widgets are lost when the gateway stops, and the tokens are static development values.

## Prerequisites

- Go 1.26+
- Terraform 1.6+ (examples verified with 1.17.0)

## 1. Build and install the provider locally

No release of `aurimasniekis/terralink` has been published yet, so install a local build with a Terraform `dev_overrides` CLI configuration. Run these commands from the repository root:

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

With `dev_overrides`, skip `terraform init`. Terraform prints a warning that overrides are in effect.

## 2. Start Foo Link

```sh
FOO_API_TOKEN=dev-token go run ./examples/foo-link/cmd/foo-gateway -addr 127.0.0.1:8080
```

For the static example, start a second server of the same Link in another terminal:

```sh
FOO_API_TOKEN=dev-token go run ./examples/foo-link/cmd/foo-gateway -addr 127.0.0.1:8081
```

The gateway needs `FOO_API_TOKEN` for lifecycle calls. Schema endpoints are public unless `FOO_SCHEMA_TOKEN` is set. Authentication is entirely the gateway's own middleware; the Terralink SDK has no opinion on it.

## 3. Gateway-hosted definitions

```sh
cd examples/foo-link/terraform/gateway-hosted
export TF_VAR_foo_api_token=dev-token
terraform apply
```

Expected output (IDs and times differ):

```text
  # terralink_foo_widget.example will be created
  + resource "terralink_foo_widget" "example" {
      + created_at         = (known after apply)
      + id                 = (known after apply)
      + name               = "example"
      + region             = "eu-west"
      + size               = 3
      + tags               = {
          + "team" = "platform"
        }
      + terralink_contract = "sha256:3235198a02eee238a4af8a80afa42df1e35c4bc2407fd70a7bb59df7da095231"
      + token              = (sensitive value)
    }
...
Warning: Terralink: Link "foo" is not pinned

Link "foo" is not pinned. Fetched version 1.0.0 with digest
sha256:3235198a02eee238a4af8a80afa42df1e35c4bc2407fd70a7bb59df7da095231 from
http://127.0.0.1:8080/terralink/v1/links/foo/schema and recorded it in
.terralink.cache. ...

Apply complete! Resources: 1 added, 0 changed, 0 destroyed.

Outputs:

created_at = "2026-12-10T11:55:20Z"
widget_id = "wdg-74db0761abeb"
```

What happened:

- The provider read `terralink.hcl`, fetched the definitions, and froze them before Terraform asked for schemas.
- It recorded the definitions in `.terralink.cache` next to `terralink.hcl`.
- Later runs use the cache and make **no** schema request, so the unpinned warning does not reappear.
- `terralink_contract` records which contract planned the resource. A saved plan is never applied under a different contract.

Things to try:

```sh
terraform plan                       # No changes. (definitions come from the cache)

# Import an existing widget
terraform state rm terralink_foo_widget.example
terraform import terralink_foo_widget.example "$(terraform output -raw widget_id)"   # Import successful!

# Wrong credentials: the service rejects them and Terralink reports it clearly
TF_VAR_foo_api_token=wrong terraform plan
#   Error: Cannot use Foo Link at http://127.0.0.1:8080: Missing or invalid bearer token
#   Error code: unauthenticated
```

To adopt new definitions deliberately, for example after the Link is upgraded, set a new `digest` pin in `terralink.hcl` or run once with `TERRALINK_REFRESH=foo`.

## 4. Static definitions, custom prefix, two servers

```sh
cd examples/foo-link/terraform/static
export TF_VAR_foo_api_token=dev-token
terraform apply
```

```text
tl_foo_widget.secondary: Creating...
tl_foo_widget.primary: Creating...
tl_foo_widget.secondary: Creation complete after 0s [id=wdg-ad92236ae1d9]
tl_foo_widget.primary: Creation complete after 0s [id=wdg-b0e3383b6265]

Apply complete! Resources: 2 added, 0 changed, 0 destroyed.
```

- `prefix = "tl"` in `terralink.hcl` names the types `tl_foo_*`, so the provider's local name in `required_providers` must also be `tl`.
- Each provider alias sets `link = "foo"` and its own `endpoint`. `tl_foo_widget.primary` is created on `:8080` and `tl_foo_widget.secondary` on `:8081`.
- File sources are read directly and never cached.

Regenerate the static schema after changing `foolink`:

```sh
go run ./examples/foo-link/cmd/foo-export -out examples/foo-link/schemas/foo.schema.json
```

## Cleanup

```sh
terraform destroy          # in each example directory
rm -f .terralink.cache terraform.tfstate*
```

Then stop the gateways with Ctrl-C.
