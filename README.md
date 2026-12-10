# Terralink

Terralink lets a service ship Terraform support as a **Link**, without writing or releasing a Terraform provider.

- A Link publishes a declarative schema and implements a small, open HTTP+JSON protocol.
- One shared provider, `terralink`, turns Link schemas into typed Terraform resources and data sources: real plan diffs, replace-on-change, validation, import, drift detection, sensitive values and editor documentation.

> **Status: pre-release.** The provider address is `aurimasniekis/terralink`, but no release has been published to the registry yet, so install it locally for now (see the example). See [PROGRESS.md](PROGRESS.md) for what is done and how it was verified, and [READINESS.md](READINESS.md) for the GA criteria and why it is not production-ready yet.

```hcl
# terralink.hcl: where definitions come from (nothing else)
terralink {
  version = 1
  prefix  = "tl"
}

link "foo" {
  source = "https://foo.example.com/terralink/v1/links/foo/schema"
  digest = "sha256:3235198a02eee238a4af8a80afa42df1e35c4bc2407fd70a7bb59df7da095231"
}
```

```hcl
# main.tf: how to reach each server, and what to manage
terraform {
  required_providers {
    tl = { source = "aurimasniekis/terralink" }
  }
}

provider "tl" {
  link     = "foo"
  endpoint = "https://foo.example.com"
  headers  = { Authorization = "Bearer ${var.foo_token}" }
}

resource "tl_foo_widget" "example" {
  name   = "example"
  region = "eu-west"
}
```

## How it works

1. When a provider process starts, Terralink reads `terralink.hcl` and resolves each Link, from the committed `.terralink.cache` when possible or from its source otherwise.
2. It verifies digest pins and validates the definitions, then **freezes** them before Terraform asks for any schema. The schema cannot change within a process.
3. Each provider configuration talks to one Link gateway. Every request carries the contract digest, and a computed `terralink_contract` attribute stops a saved plan from being applied under different definitions.
4. Authentication is whatever the service already uses. Terralink sends the headers you configure and never interprets them.

Read the [architecture overview](docs/architecture/index.md) and [decision records](docs/architecture/adr/).

## Repository layout

| Path | Contents |
|---|---|
| `main.go`, `internal/` | The Terraform provider |
| `sdk/` | Go SDK, a separate module that depends only on the standard library: schema model, canonical digest, protocol types, Link registration, HTTP gateway, test harness |
| `sdk/adapters/` | fasthttp and Fiber adapters (separate modules) and tested mounts for popular routers |
| `cmd/terralink/` | Tooling for Link authors: `validate`, `diff`, `conformance`, `docs` |
| `examples/foo-link/`, `examples/platform-link/` | Reference Links: gateways, static exports, and runnable Terraform configurations |
| `docs/` | Documentation site (VitePress), including generated reference pages for the example Links |
| `scripts/` | Release smoke test and versioned docs build |

## Try it

Follow [examples/foo-link/README.md](examples/foo-link/README.md). It builds the provider, starts Foo Link, and applies, imports and destroys widgets with Terraform.

## Write a Link

```go
l := link.New(link.Info{ID: "foo", Name: "Foo Link", Version: "1.0.0"})
l.Resource("widget", widgetSchema, widgetHandler)
frozen, _ := l.Freeze()
http.ListenAndServe(":8080", yourAuth(gateway.MustNew([]*link.Frozen{frozen})))
```

See [Authoring a Link](docs/authoring/go-sdk.md) and the [protocol reference](docs/reference/protocol.md) for implementations in other languages.

## Development

```sh
go test -race ./... && (cd sdk && go test -race ./...)          # unit tests
TF_ACC=1 go test ./internal/provider/ ./internal/e2e/            # real Terraform; set TF_ACC_TERRAFORM_PATH to choose a binary
(cd docs && pnpm install && pnpm dev)                            # docs site
goreleaser release --snapshot --clean --skip=sign && scripts/release-smoke.sh   # release archives, installed and applied
```

Install the author tooling with `go install github.com/aurimasniekis/terraform-provider-terralink/cmd/terralink@latest`. Releasing is described in [docs/contributing/releasing.md](docs/contributing/releasing.md).

See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MPL-2.0](LICENSE)
