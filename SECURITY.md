# Security policy

## Reporting a vulnerability

Please **do not** open a public issue. Use GitHub's private vulnerability reporting ("Report a vulnerability" on the repository's Security tab). Include:

- affected versions or commits;
- a description and reproduction steps;
- the impact you expect.

We aim to acknowledge reports within 5 working days. TerraLink is an early 0.x release. Only the latest 0.x minor version is supported, and fixes land on `main` and ship in a new patch or minor release. Older 0.x versions do not receive fixes, so upgrade to the latest.

## Security model

| Boundary | Guarantee |
|---|---|
| Schema-fetch credentials (`terralink.hcl` `headers`) | Sent only to the configured source origin and dropped on cross-origin redirects. Never sent to runtime endpoints, written to `.terralink.cache`, or logged. |
| Schema-fetch redirects | When the source is on a public address, a redirect may not reach a loopback, private, link-local or CGNAT address. The check runs on the address actually dialled. Without a proxy, this blocks SSRF to cloud metadata and internal services. |
| Runtime credentials (provider `headers`, sensitive) | Sent only to the configured `endpoint`. Runtime calls never follow redirects. Header values are never logged or included in diagnostics. |
| Transport | HTTPS with TLS ≥ 1.2 is required, except for loopback hosts. URLs with embedded credentials are rejected. |
| Definitions | Size, depth, count and time limits apply. Parsing is strict (no duplicate keys or unknown fields). Digest pins are verified on every fetch and every cache hit, and cache entries are re-verified on every read. |
| Schema contents | A schema cannot set or redirect runtime endpoints or headers. |
| Gateway responses | Checked against the frozen contract: unknown attributes, wrong types and changed planned values are rejected. Responses are size-limited. |
| SDK gateway | Panics and plain handler errors produce a generic `internal` error, without stack or error text. Request bodies are size-limited, and unknown fields are rejected. |
| `.terralink.cache` | Written atomically, and symlinked targets are refused. Read as a size-bounded regular file; FIFOs and devices are rejected without blocking. The lock directory must belong to the current user. |

Authentication and authorization of Link operations are the **service's** responsibility. The SDK deliberately provides none.

Values marked `sensitive` are redacted from plan output but, like every Terraform attribute, are stored in Terraform state. Protect your state backend.

The full threat model, with the test that verifies each control and the remaining risks, is in [docs/architecture/threat-model.md](docs/architecture/threat-model.md).
