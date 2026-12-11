# Threat model

This page lists what TerraLink protects, who it protects against, which controls exist, the test that checks each control, and the risks that remain. For how to report a vulnerability, see `SECURITY.md` in the repository.

## Assets

| Asset | Where it lives |
|---|---|
| Runtime credentials | Provider-block `headers` (sensitive), usually fed from variables. |
| Schema-fetch credentials | `terralink.hcl` `headers`, usually via `env()`. |
| The contract | The frozen Link definition and its digest. It decides what Terraform plans and what the gateway is asked to do. |
| Managed objects | Whatever the service creates on behalf of Terraform. |
| Terraform state | May contain sensitive attribute values (but never write-only ones). |

## Trust boundaries

```
terralink.hcl ──(1)──► schema source (URL or file)
     │
.terralink.cache (committed) ──(2)──► provider process ──(3)──► Link gateway (service)
                                           ▲
                               Terraform core (gRPC, local)
```

1. **Provider → schema source.** The source can be a gateway, a CDN, a raw Git host, or a local file. The source is trusted to publish the contract *only* when no digest pin is set. With a pin, the digest is the source of truth.
2. **Repository → provider.** `terralink.hcl` and `.terralink.cache` are trusted the way the rest of the Terraform configuration is: whoever can change them can change what Terraform does.
3. **Provider → gateway.** The gateway is trusted with the objects it manages. It is not trusted to return well-formed or contract-conforming data.

Terraform core and the local machine are trusted. TerraLink does not defend against a compromised Terraform binary, plugin cache, or host.

## Threats and controls

| # | Threat | Control | Verified by |
|---|---|---|---|
| T1 | A schema source returns a different contract than the one reviewed. | Digest pins (`digest = "sha256:…"`) are checked on every fetch **and every cache hit**. Unpinned Links warn and show the digest to pin. A pin covers the contract, not documentation text ([ADR 0013](./adr/0013-digest-excludes-docs.md)): a source can change descriptions, examples and deprecation messages under a pin, which cannot change plans or requests. `link.runtime_hint`, `link.auth_notes_md`, `link.homepage` and `link.support` guide which endpoint and credential flow users configure, so they stay in the digest; the change shows in the committed `.terralink.cache` and in `terralink diff`. | `TestPinHoldsAgainstConsistentlyRewrittenCache`, pin tests in `internal/snapshot` |
| T2 | A contract changes between `plan` and `apply` (saved plans, concurrent runs). | The `terralink_contract` attribute and the request `contract` field. Gateways answer `incompatible_contract` for digests they do not serve. | `TestSavedPlanRejectsContractChange` (e2e), conformance "wrong contract" check |
| T3 | A tampered or corrupt `.terralink.cache` is used. | Strict parsing, a size bound, digest re-verification on every read, and Link-ID checks. Corrupt entries are re-fetched, or are a hard error in offline and readonly modes. | `TestCorruptCache`, `internal/cache` tests |
| T4 | A cache path is swapped for a symlink, FIFO or device. | Writes refuse symlink targets and replace the file atomically. Reads open the file once (non-blocking on Unix) and require a regular file. The per-user lock directory must be a directory owned by the user. | `TestWriteRefusesSymlinkAndRoundTrips`, `TestReadRejectsFIFOWithoutBlocking` |
| T5 | Schema-fetch credentials leak to another host via redirects. | Configured headers, `Authorization` and `Cookie` are removed on cross-origin redirects. HTTPS-to-HTTP redirects are refused, with at most 5 redirects. | `TestSchemaFetchHeadersStayOnOrigin` |
| T6 | SSRF: a public schema source redirects the provider to an internal service, such as cloud metadata at `169.254.169.254`. | After a redirect, the dialled IP address is checked. If the origin was public, loopback, private, link-local, CGNAT and unspecified addresses are refused. The check runs at dial time, so DNS rebinding cannot bypass it. | `TestRedirectFromPublicToPrivateIsRefused`, `TestIsPublic` |
| T7 | Runtime credentials leak to another host. | Runtime calls never follow redirects. Endpoints with credentials, a query string or a fragment are rejected. A schema cannot set runtime endpoints or headers. | `TestNoRedirectsAndNoCredentialLeak`, `TestOptionsValidation` |
| T8 | Credentials appear in logs, diagnostics, state or the cache. | Header values are never logged. URLs are logged without query strings. Credentials are never part of cache fingerprints. | `TestCredentialsAreNeverLoggedOrStored` (e2e, TRACE logging, wrong-token failure path) |
| T9 | Plaintext transport. | `https://` with TLS ≥ 1.2 is required, except for loopback hosts. | `internal/defs` tests, `TestOptionsValidation` |
| T10 | A malicious or broken gateway sends oversized or malformed responses, or changes planned values. | Responses are capped at 16 MiB, decoded strictly, and checked against the frozen contract. Changed known values and unknown attributes are errors. | `TestOversizedResponseIsRejected`, contract checks in `sdk/link`, the conformance suite |
| T11 | Resource exhaustion through definitions. | Definitions are capped at 4 MiB, a nesting depth of 64, 512 types per Link and 1024 attributes per type. Fetch timeouts default to 30s (at most 5m). Duplicate keys and unsafe integers are rejected. | `sdk/schema` tests, `FuzzParse`, `FuzzCanonicalJSON` |
| T12 | A client floods a gateway built with the SDK, or probes its internals. | Request bodies are limited (16 MiB by default, 413 above), unknown fields and mistyped input are rejected, and panics become a generic `internal` error with no stack trace. | `sdk/gateway` and `sdk/link` tests |
| T13 | Retried writes create duplicates. | Create is retried only when the request provably never reached the gateway, the gateway answered `rate_limited` or `unavailable`, or the type declares `idempotent_create`. Ambiguous creates are recovered through `natural_key` lookup. | `TestAccAmbiguousCreateIsNotRetried`, `TestAccNaturalKeyRecovery` |
| T14 | Secrets persist in state. | `write_only` attributes (Terraform 1.11 and later) are never stored in plan or state. | `TestAccWriteOnly` |

## Out of scope: the service's job

- **Authentication and authorization.** The SDK has none by design. Services put their own middleware in front of the handler. See [Web frameworks](../authoring/frameworks.md).
- **Rate limiting and abuse protection** on gateways. The SDK provides `link.RateLimited`, and the provider honours `Retry-After` up to 60s.
- **Audit logging.** The SDK offers observer hooks. The request context carries the original HTTP request for the service's own logging.

## Residual risks

- **Unpinned Links trust the source, and the committed cache.** Without a pin, whoever controls the source (on first fetch or refresh) or can change `.terralink.cache` in the repository chooses the contract. Mitigations: pin production Links, and review cache changes with `terralink diff` in pull requests.
- **HTTP proxies hide the dialled address.** When `HTTPS_PROXY` is set, the SSRF guard sees the proxy, not the destination, so the proxy's own policy applies.
- **Internal sources may redirect internally.** A source configured on a private address may redirect to other private addresses. The configuration author chose that network.
- **State holds sensitive values.** As with any provider, `sensitive` attributes are redacted in output but stored in state. Protect the state backend, or use `write_only`.
- **Terraform core logs are outside TerraLink's control.** The redaction test checks TerraLink's own log lines. It also reports, without failing, whether Terraform core's TRACE log recorded the values; in the current test it did not.
- **No independent security review** has been carried out yet.
