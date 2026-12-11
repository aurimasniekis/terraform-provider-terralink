# FAQ

## General

### Is TerraLink a hosted service?

No. There is no TerraLink account, control plane or registry. The provider runs inside Terraform and talks directly to your services. The only things TerraLink publishes are the provider binary, the Go SDK and the specifications.

### Do Terraform users need to install anything besides the provider?

No. Everything happens inside `terraform init`, `plan` and `apply`. The `terralink` command-line tool is for Link authors and CI.

### Does it work with OpenTofu?

It uses the standard plugin protocol and might work, but it is not tested. Until OpenTofu has a CI lane, treat it as unsupported.

### Why do I need a separate `terralink.hcl` file? Why not put sources in the provider block?

Terraform asks a provider for its schema **before** it evaluates provider blocks, and the schema is exactly what the Link definitions determine. The definitions therefore have to be known from somewhere Terraform does not evaluate: a file in the working directory. The provider block holds everything that can wait: endpoint, credentials, TLS and timeouts. See [ADR 0002](../architecture/adr/0002-definitions-file.md).

### Why not cache inside `.terraform/`?

The plugin protocol gives providers no cache location. Writing into `.terraform/` would rely on undocumented behaviour, and it would hide the contract from code review. A visible, committed `.terralink.cache` works in every Terraform setup, and makes contract changes reviewable. See [ADR 0003](../architecture/adr/0003-terralink-cache.md).

### Why does my type need a prefix, and why must it match `required_providers`?

Terraform infers a resource's provider from the part of its type name before the first underscore: `tl_foo_widget` belongs to the provider with local name `tl`. The default prefix is `tl`, and you can choose another in `terralink.hcl`. See [ADR 0008](../architecture/adr/0008-type-prefix.md).

## Using Links

### What happens if the Link's service deploys a new definition while I'm running `terraform apply`?

Nothing. The provider froze its definitions before Terraform asked for a schema, and a running process never reads them again. Your project keeps using the contract recorded in `.terralink.cache` until you adopt a new one deliberately. If the service stops serving your contract, requests fail with `incompatible_contract` and nothing is changed.

### Can I use the same Link against several servers or regions?

Yes. Declare one provider configuration per server with aliases. See [Multiple Links and servers](../guide/multiple-links.md).

### Where do credentials go?

In provider-block `headers`, ideally from sensitive variables: `headers = { Authorization = "Bearer ${var.token}" }`. What the headers mean is up to each service. If fetching a definition needs credentials too, they go in `terralink.hcl` with `env("NAME")` and are used only for that fetch. TerraLink never logs header values, never stores them in `.terralink.cache`, and never sends schema-fetch headers to runtime endpoints, or the reverse.

### Can I see a Link's resources in the Terraform Registry?

No. The Registry documents the provider's own schema, and Link types come from your project's definitions. Link owners publish reference pages generated with [`terralink docs`](../authoring/publishing-docs.md), and your editor shows each attribute's documentation on hover.

### Does CI need network access to the definitions' sources?

Not with a committed `.terralink.cache`. A matching entry is used without any request. Set `TERRALINK_OFFLINE=1` to forbid fetching entirely, and `TERRALINK_CACHE=readonly` to fail rather than change the cache. See [Running in production](../guide/operations.md).

## Building Links

### Do I have to use Go?

No. The protocol is plain HTTP and JSON, specified in Markdown, OpenAPI and JSON Schema. A standard-library Python implementation in the repository passes the same conformance suite as the Go SDK. See [Any language](../authoring/any-language.md).

### Does the SDK handle authentication?

No, deliberately. Mount the gateway behind the middleware your service already uses. Handlers receive the request's context, so your identity and authorization data are available. See [Web frameworks](../authoring/frameworks.md).

### What happens if a create succeeds but the response is lost?

That depends on what the type declares:

- **`idempotent_create`:** the provider retries with the same `Idempotency-Key`, and your gateway returns the instance it already created.
- **`natural_key`:** the provider looks the instance up instead of creating a duplicate.
- **Neither:** the provider does not retry. It tells the user how to import the object if it exists.

See [ADR 0009](../architecture/adr/0009-write-retries.md) and [ADR 0010](../architecture/adr/0010-async-and-recovery.md).

### How do I change a Link without breaking users?

Treat the definition as a public API:

- Run [`terralink diff --fail-on breaking`](../reference/cli.md#terralink-diff) in CI.
- Serve old contracts alongside new ones while users upgrade.
- Use declarative migrations for state changes.
- Mark types `removed` instead of deleting them.

See [Evolving a Link](../authoring/evolving.md).

### Is a documentation change a new contract?

No. The digest covers the contract form of the definition, which leaves out descriptions, examples, notes, deprecation messages and the Link's name and support details ([ADR 0013](../architecture/adr/0013-digest-excludes-docs.md)). A documentation fix keeps the digest, so pins keep working; projects see the new text when they refresh their `.terralink.cache`.
