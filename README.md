<div align="center">

<img src="docs/public/logo.svg" alt="Terralink" width="96" height="96">

# Terralink

**Terraform support for your service, without writing a provider.**

Describe your resources once, serve a small open HTTP protocol,<br>
and your users get real, typed Terraform resources through one shared provider.

[![CI](https://github.com/aurimasniekis/terraform-provider-terralink/actions/workflows/ci.yml/badge.svg)](https://github.com/aurimasniekis/terraform-provider-terralink/actions/workflows/ci.yml)
[![License: MPL-2.0](https://img.shields.io/badge/license-MPL--2.0-blue)](LICENSE)
![Terraform 1.6+](https://img.shields.io/badge/terraform-1.6%2B-7c5cff)
![Go 1.26+](https://img.shields.io/badge/go-1.26%2B-00add8)
![Status: pre-release](https://img.shields.io/badge/status-pre--release-orange)

[**Documentation**](https://aurimasniekis.github.io/terraform-provider-terralink/) ·
[Quick start](https://aurimasniekis.github.io/terraform-provider-terralink/guide/getting-started) ·
[Build a Link](https://aurimasniekis.github.io/terraform-provider-terralink/authoring/) ·
[Protocol](https://aurimasniekis.github.io/terraform-provider-terralink/reference/protocol) ·
[Status](https://aurimasniekis.github.io/terraform-provider-terralink/project/status)

</div>

---

Every internal service eventually needs Terraform support, and every service team faces the same choice:

- **Write a provider.** This means Go, the plugin framework, signing keys, a Registry listing and a release for every API change.
- **Use a generic REST provider.** Plans then show JSON strings instead of attributes, with no validation and no replace-on-change.

**Terralink offers a third option.** A service publishes a **Link**: a declarative definition of its resources plus a handful of HTTP endpoints. One shared provider, `terralink`, turns that definition into ordinary, typed Terraform resources. These come with real plan diffs, validation, import, drift detection, sensitive and write-only values, and hover documentation in the editor.

## See it

**Your service** describes its resources with the Go SDK (or [any language](https://aurimasniekis.github.io/terraform-provider-terralink/authoring/any-language)):

```go
l := link.New(link.Info{ID: "foo", Name: "Foo Link", Version: "1.0.0"})

l.Resource("widget", schema.Resource{
    Identity:  schema.Identity{Attributes: []string{"id"}},
    Lifecycle: schema.Lifecycle{Update: true},
    Attributes: map[string]*schema.Attribute{
        "id":     {Type: schema.TypeString, Computed: true, Stable: true},
        "name":   {Type: schema.TypeString, Required: true},
        "region": {Type: schema.TypeString, Required: true, ReplaceOnChange: true,
            Validators: &schema.Validators{OneOf: []string{"eu-west", "us-east"}}},
        "size":   {Type: schema.TypeInt64, Optional: true, Computed: true, Default: int64(1)},
    },
}, widgets) // your Create, Read, Update and Delete

frozen, _ := l.Freeze()
http.ListenAndServe(":8080", yourAuth(gateway.MustNew([]*link.Frozen{frozen})))
```

**Your users** write plain Terraform:

```hcl
# terralink.hcl: which Links this project uses, and where their definitions come from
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
# main.tf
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

resource "tl_foo_widget" "api" {
  name   = "api"
  region = "eu-west"
  size   = 3
  tags   = { team = "platform" }
}
```

**And they get real Terraform plans.** This is unedited output from Terraform 1.17 after changing `region` and `size`:

```text
  # tl_foo_widget.api must be replaced
-/+ resource "tl_foo_widget" "api" {
      ~ created_at         = "2026-12-10T14:54:34Z" -> (known after apply)
      ~ id                 = "wdg-77e64c8e96d8" -> (known after apply)
        name               = "api"
      ~ region             = "eu-west" -> "us-east" # forces replacement
      ~ size               = 3 -> 5
        tags               = {
            "team" = "platform"
        }
      ~ token              = (sensitive value)
        # (1 unchanged attribute hidden)
    }

Plan: 1 to add, 0 to change, 1 to destroy.
```

## How it works

<p align="center">
  <img src="docs/public/img/how-it-works.svg" alt="Terraform talks to the shared terralink provider, which resolves each Link definition once, pinned and cached, and then calls the service's Link gateway over HTTP+JSON" width="900">
</p>

1. **Resolve.** When Terraform starts the provider, it reads `terralink.hcl`. It takes each Link's definition from the committed `.terralink.cache`, or fetches it once and checks it against the digest pin.
2. **Freeze.** The definitions are validated and frozen *before* Terraform asks for a schema. A run can never see two versions of a Link.
3. **Serve.** Each provider block talks to one Link gateway. Every request carries the contract digest, so a saved plan cannot be applied under different definitions.

Everything happens inside ordinary `terraform` commands. There is no extra CLI step and no hosted control plane.

## Features

**For Terraform users**
- Typed attributes, plan diffs, `# forces replacement`, plan-time validation and defaults
- `terraform import`, `import` blocks, and import by resource identity (Terraform 1.12+)
- Drift detection, sensitive values, and write-only values (Terraform 1.11+)
- Several Links, or several servers of one Link, through ordinary provider aliases
- A configurable type prefix (`tl_foo_widget`), with `moved` blocks to migrate between prefixes

**For service teams**
- A [Go SDK](https://aurimasniekis.github.io/terraform-provider-terralink/authoring/go-sdk) that depends only on the standard library and has no opinion about authentication
- Tested mounts for net/http, chi, gorilla/mux, gin, Echo, fasthttp and Fiber
- An [open protocol](https://aurimasniekis.github.io/terraform-provider-terralink/reference/protocol), specified in Markdown, OpenAPI 3.1 and JSON Schema. A [Python implementation](examples/python-link) passes the same conformance suite as the Go SDK.
- Asynchronous operations, idempotent retries, eventual consistency and lost-response recovery built into the protocol
- Tooling: `terralink validate`, `diff` (classifies breaking changes), `conformance` and `docs` (Registry-style reference pages)

**For platform teams**
- One provider to review, mirror and upgrade. It changes only for engine and protocol work, never because a Link changed.
- Contracts pinned by digest and committed in `.terralink.cache`, so upgrades are reviewable diffs
- `TERRALINK_CACHE=readonly` and `TERRALINK_OFFLINE=1` for CI and air-gapped runners
- A [threat model](https://aurimasniekis.github.io/terraform-provider-terralink/architecture/threat-model) that ties every control to a test

## Get started

| I want to… | Start here |
|---|---|
| Try it locally in five minutes | [Quick start](https://aurimasniekis.github.io/terraform-provider-terralink/guide/getting-started) |
| Understand the model | [What is Terralink?](https://aurimasniekis.github.io/terraform-provider-terralink/introduction/what-is-terralink) · [Core concepts](https://aurimasniekis.github.io/terraform-provider-terralink/introduction/concepts) |
| Decide whether it fits | [Why Terralink](https://aurimasniekis.github.io/terraform-provider-terralink/introduction/why), including when it doesn't |
| Build a Link for my service | [Building a Link](https://aurimasniekis.github.io/terraform-provider-terralink/authoring/) |
| Run it in CI and production | [Running in production](https://aurimasniekis.github.io/terraform-provider-terralink/guide/operations) |

## Status

> [!WARNING]
> **Terralink is pre-release and not production-ready yet.** No version has been published to the Terraform Registry, so [install a local build](https://aurimasniekis.github.io/terraform-provider-terralink/guide/installation) for now.

What has been verified so far:

- Every design guarantee has a named test.
- Acceptance tests pass on Terraform 1.6 through 1.17.
- A 20-minute soak test with injected faults ran clean.
- `govulncheck` is clean.

What is still open:

- CI has not run on Linux and Windows yet.
- No signed release exists yet.
- No independent security review has been done.
- No production Link exists yet.

See the [project status](https://aurimasniekis.github.io/terraform-provider-terralink/project/status) and the detailed [readiness report](READINESS.md).

## Repository

| Path | Contents |
|---|---|
| `main.go`, `internal/` | The Terraform provider |
| `sdk/` | The Go SDK (separate module, standard library only): schema model, canonical digest, protocol types, Link registration, HTTP gateway, test harness, conformance suite, docs generator |
| `sdk/adapters/` | fasthttp and Fiber adapters (separate modules) and tested mounts for other routers |
| `cmd/terralink/` | Author tooling: `validate`, `diff`, `conformance`, `docs` |
| `examples/` | Foo Link (in Go and Python) and Platform Link, with runnable Terraform configurations |
| `docs/` | The [documentation site](https://aurimasniekis.github.io/terraform-provider-terralink/) (VitePress) |

```sh
go test -race ./... && (cd sdk && go test -race ./...)                  # unit tests
TF_ACC=1 go test ./internal/provider/ ./internal/e2e/                    # against real Terraform
(cd docs && pnpm install && pnpm dev)                                    # documentation site
go install github.com/aurimasniekis/terraform-provider-terralink/cmd/terralink@latest   # author tooling
```

## Contributing

Contributions are welcome. Bug reports, documentation fixes and feedback from building a real Link are especially valuable. Read [CONTRIBUTING.md](CONTRIBUTING.md), and report security issues as described in [SECURITY.md](SECURITY.md).

## License

[Mozilla Public License 2.0](LICENSE)
