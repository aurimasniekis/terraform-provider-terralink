# Core concepts

TerraLink adds a small number of ideas to Terraform. Each section below explains one, and links to where it is specified in full.

## Link

A **Link** is a service's Terraform surface. Every Link has an id, a name and a version: Foo Link has the id `foo`, and the Platform Link has `platform`. Each Link brings two things:

- **A definition:** a JSON document in the `terralink.schema/v1` format. It describes the Link's resources and data sources, their attributes, types, validation, defaults, lifecycle and documentation.
- **A gateway:** HTTP endpoints that implement [protocol v1](../reference/protocol.md) for those resources. They handle create, read, update, delete and import for resources, read for data sources, and a handshake.

The gateway can also serve its own definition, which is the usual way to publish it. The definition can equally live in a file, a CDN, object storage or a Git repository.

::: tip Naming
Links are named after their service: *Foo Link*, *Platform Link*, *DNS Link*. In Terraform, a Link's types are `<prefix>_<link>_<type>`, for example `tl_foo_widget`.
:::

## Contract and digest

A Link's **contract** is its exact definition document. It is identified by its **digest**: `sha256:` followed by the SHA-256 of the canonical form of the document without its documentation (its [contract form](../reference/canonical-json.md#contract-form), RFC 8785 JSON canonicalization).

- Any change to types, attributes, flags, validators, defaults, identity, lifecycle or migrations is a new contract with a new digest. Descriptions, examples and deprecation messages are not part of it ([ADR 0013](../architecture/adr/0013-digest-excludes-docs.md)), so a documentation fix keeps the digest. The Link's `version` field is part of the contract; the digest is what TerraLink checks.
- The same document produces the same digest in every language. The canonical form is specified, and test vectors are published.
- A gateway can serve several contracts at once, so projects can upgrade at their own pace.

## Frozen snapshot

When Terraform starts the provider, and **before** it asks for any schema, TerraLink builds a **snapshot**:

1. It reads `terralink.hcl`.
2. For each Link, it takes the definition from `.terralink.cache` if possible, and otherwise from its source.
3. It checks any digest pin and validates every document.
4. It freezes the result.

From then on the snapshot never changes, whatever happens to the files or the network. If anything fails, the provider exposes **no** Link types at all, never a partial set, and the error explains why.

This is what makes a network-defined schema safe: one process can never see two versions of a Link. [Why the snapshot is frozen before serving](../architecture/index.md#why-the-snapshot-is-frozen-before-serving) explains it in depth.

## `terralink.hcl`

The project file that lists **which** Links a Terraform project uses and **where their definitions come from**. It holds nothing else, so the same file works for every environment.

```hcl
link "foo" {
  source = "https://foo.example.com/terralink/v1/links/foo/schema"
  digest = "sha256:ed7550c47c2758e78bd6b385358f236efc57eda65f96a877a84fc030d4a5cfa4"
}
```

It must live in a separate file, not in a provider block, because Terraform asks a provider for its schema *before* it evaluates provider blocks. See [Configuration](../guide/configuration.md#terralink-hcl).

## `.terralink.cache`

A file the provider maintains next to `terralink.hcl`. It records each URL-sourced Link's source, pin fingerprint, digest and full definition. **Commit it**, as you would `.terraform.lock.hcl`:

- Every run, teammate and CI job uses exactly the same contracts.
- A cache hit makes no network request, so plans also work when a schema endpoint is down, and offline.
- Adopting a new Link version is a visible diff in a pull request.

It never contains credentials or timestamps. See [Pinning, caching and upgrades](../guide/contracts.md).

## Provider configuration: one Link each

Runtime settings live in ordinary Terraform `provider` blocks: the endpoint, headers with your credentials, TLS settings, timeouts and retries. **Each provider configuration serves exactly one Link.** Aliases let one project use several Links, or several servers of the same Link:

```hcl
provider "tl" {
  alias    = "foo_eu"
  link     = "foo"
  endpoint = "https://foo-eu.example.com"
}

provider "tl" {
  alias    = "foo_us"
  link     = "foo"
  endpoint = "https://foo-us.example.com"
}
```

See [Multiple Links and servers](../guide/multiple-links.md).

## Type prefix

Every Link type name starts with a **prefix**, `tl` by default, so Foo Link's widget is `tl_foo_widget`. Terraform finds a resource's provider from the part of the type name before the first underscore, so the `required_providers` local name **must** equal the prefix:

```hcl
terraform {
  required_providers {
    tl = { source = "aurimasniekis/terralink" }
  }
}
```

To use another prefix, for example because another provider already uses `tl`, set it in `terralink.hcl` and use the same local name:

```hcl
terralink {
  version = 1
  prefix  = "acme"   # types become acme_foo_widget
}
```

The prefix belongs to the project, not to the Link. It is not part of the contract, so a Link never needs to know it.

## `terralink_contract`

Every Link resource has a computed `terralink_contract` attribute. It holds the digest of the contract the instance was last created, updated or imported with.

Terraform re-plans when you apply. If the definitions changed between `terraform plan -out` and `terraform apply`, the planned value no longer matches. Terraform then stops with *Provider produced inconsistent final plan* and shows both digests, and nothing is changed. Every request to the gateway also carries the digest, and a gateway that does not serve that contract refuses it with `incompatible_contract`.

## Gateway responsibilities

TerraLink deliberately leaves these to the service:

- **Authentication and authorization.** TerraLink sends the configured headers and never interprets them.
- **Business rules and storage.** These live in the handlers.
- **Returning configured values unchanged.** If a gateway changes a value the user set, the provider reports an error instead of letting state drift.

In return, the protocol takes care of retries with idempotency keys, asynchronous operations, eventual consistency, rate limits, and recovering a create whose response was lost. The [protocol reference](../reference/protocol.md) defines each.
