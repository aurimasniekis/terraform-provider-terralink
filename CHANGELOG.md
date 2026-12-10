# Changelog

All notable changes are recorded here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org/).

## Unreleased

Nothing has been released yet. The first release will include:

### Provider

- Typed Link resources and data sources, built from definitions frozen when the provider starts.
- Definitions declared in `terralink.hcl` (URL or file sources, digest pins, schema-fetch headers and TLS) and recorded in a committed `.terralink.cache`, with offline, readonly and refresh modes.
- Short type names with the default `tl` prefix (`tl_foo_widget`), a configurable prefix, and `moved` support for changing it.
- One Link per provider configuration, with aliases for several servers.
- Contract enforcement through `terralink_contract`.
- Retries with backoff, `Retry-After` and immediate cancellation. Creates are retried only when that is safe.
- Asynchronous operations with timeout and resume, natural-key recovery after a lost create response, and read-after-write consistency windows.
- Declarative state upgrades.
- Write-only attributes (Terraform 1.11+) and resource identity with import by identity (Terraform 1.12+).
- Safeguards: SSRF protection for schema-fetch redirects, credential isolation, size and depth limits, and redaction of credentials from logs.

### SDK

- `link`, `gateway`, `schema`, `protocol`, `linktest`, `conformance`, `observe` and `docgen` packages, built on the standard library only.
- fasthttp and Fiber v3 adapters, plus tested mounts for net/http, chi, gorilla/mux, gin and Echo v5.

### Protocol

- Gateways reject request field names that differ only in case, data after the JSON body, and contracts for another Link, including on the handshake.
- Delete may answer with an empty body or `204`, as the specification says.

### Examples

- Foo Link in Python (standard library only), tested with the conformance suite.

### Tooling

- `terralink validate`, `diff`, `conformance` and `docs`.
