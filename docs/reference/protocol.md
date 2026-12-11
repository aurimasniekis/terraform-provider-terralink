# Protocol v1

The TerraLink protocol is plain HTTP+JSON. Any service, in any language, can implement it. The Go SDK (`sdk/gateway`) is one implementation.

A machine-readable description is published as [OpenAPI 3.1](/schemas/terralink.openapi.v1.json). Tests keep it in sync with the reference gateway's routes and wire types. The [conformance suite](../authoring/conformance.md) checks any implementation from the outside.

All paths are relative to the `endpoint` configured in the provider block. A gateway may be mounted under a path prefix; for example, `endpoint = "https://api.example.com/terraform"` gives `https://api.example.com/terraform/terralink/v1/...`.

## Conventions

- Request and response bodies are UTF-8 JSON with `Content-Type: application/json`.
- Values follow the Link's schema:
  - Objects use attribute names as keys.
  - `null` means null.
  - Numbers are JSON number literals and must be decoded without loss (`int64` attributes are integers).
  - Sets are JSON arrays in any order.
- **Unknown values** (Terraform's "known after apply") are sent as `null`. Their location is listed in `unknown_paths` as RFC 6901 JSON Pointers, for example `/id` or `/tags/team`.
- Gateways must reject, with `400 invalid_argument`:
  - request fields the protocol does not define, with names matched exactly and case-sensitively;
  - data after the JSON body;
  - attribute names and value **types** that do not match the contract.

  Validators such as `pattern`, `one_of` and `min`/`max` are enforced by Terraform at plan time. Gateways do not have to repeat them, but must enforce their own business rules. The provider rejects unknown attributes in responses.
- Authentication is outside the protocol. The provider sends the `headers` configured in the provider block on every request. Gateways decide what they mean.

### Headers

| Header | Direction | Meaning |
|---|---|---|
| `X-Request-Id` | both | Correlation ID. The provider sends one per request, and gateways should echo it and log it. |
| `Idempotency-Key` | request | Present on `create` when the type declares `lifecycle.idempotent_create`. Retries reuse the same key. |
| `Terralink-Contract` | both | Digest of the contract in use. The provider sends it on every request, and gateways set it on schema responses. |
| `Retry-After` | response | Seconds before retrying `rate_limited` or `unavailable` responses. |

## Endpoints

| Method and path | Purpose |
|---|---|
| `GET /.well-known/terralink` | Discovery: supported protocol versions, served Links and contracts |
| `GET /terralink/v1/links/{link}/schema` | The current schema document (optional; for gateway-hosted definitions) |
| `GET /terralink/v1/links/{link}/schemas/{digest}` | A specific contract's document (optional) |
| `POST /terralink/v1/links/{link}/handshake` | Compatibility check, called once per provider configuration |
| `POST /terralink/v1/links/{link}/resources/{type}/{op}` | `op` is `create`, `read`, `update`, `delete`, `import`, `poll` or `lookup` |
| `POST /terralink/v1/links/{link}/data-sources/{type}/read` | Data source read |

### Discovery

```json
{
  "protocols": ["1"],
  "links": {
    "foo": {
      "name": "Foo Link",
      "contracts": [{ "version": "1.0.0", "digest": "sha256:0ea5…" }]
    }
  }
}
```

### Handshake

The request is `{"protocol": "1", "contract": {"link": "foo", "version": "1.0.0", "digest": "sha256:…"}, "capabilities": […]}`. `capabilities` is optional and informational in v1.

- A gateway that serves the contract responds `200` with the same `protocol` and `contract` fields, plus optional `capabilities`.
- Otherwise it responds `409` with the `incompatible_contract` code. This happens when the protocol version is unsupported, when `contract.link` is not the Link in the path, or when the digest is not served. For an unserved digest, the detail should list the contracts the gateway does serve.

Resource and data source requests carry the same `contract` and are checked the same way.

The provider never adopts a different contract at runtime.

### Resource operations

Request envelope:

```json
{
  "protocol": "1",
  "contract": { "link": "foo", "version": "1.0.0", "digest": "sha256:…" },
  "request_id": "4da2499734a9f5e2d64399481e649f71",
  "idempotency_key": "…",
  "deadline": "2026-12-10T12:00:00Z",
  "config": { },
  "prior": { },
  "planned": { },
  "unknown_paths": ["/id", "/created_at"],
  "private": { },
  "import_id": "wdg-0123456789ab",
  "operation": "create",
  "operation_id": "op-42"
}
```

| Op | Fields sent | Gateway returns |
|---|---|---|
| `create` | `config`, `planned`, `unknown_paths`, `idempotency_key` (optional) | full `state` |
| `read` | `prior`, `private` | full `state`, or `not_found` if the object is gone. After an import by identity, `prior` holds only the identity attributes, and `private` is empty. |
| `update` | `config`, `planned`, `unknown_paths`, `prior`, `private` | full `state` |
| `delete` | `prior`, `private` | `{}` or an empty body, with any 2xx status (for example `204`). `not_found` is treated as success. |
| `import` | `import_id` | full `state` |
| `poll` | `operation`, `operation_id`, and the fields of the operation being polled | as for that operation, or still pending |
| `lookup` | `config`, `planned`, `unknown_paths` | full `state` of the instance with the planned natural key, or `not_found` |

Response envelope: `{"state": {...}, "private": {...}, "operation": {...}, "diagnostics": [...]}`.

Rules for the returned state:

- `state` contains every attribute of the type. Missing attributes are treated as null.
- Every **known** value in `planned` must be returned unchanged. Only values listed in `unknown_paths` may be filled in. A changed value is a gateway bug and is reported to the user as such.
- Write-only attributes appear only in `config`. They are null in `planned` and `prior`, and are always null in returned state.
- `private` is opaque JSON that the provider stores and sends back with later operations on the same object. Use it for ETags and similar data.

### Asynchronous operations

Types that declare `lifecycle.async` may answer `create`, `update` or `delete` with **`202 Accepted`** and an `operation` instead of finishing:

```json
{
  "operation": { "id": "op-42", "poll_after": 5, "message": "provisioning" },
  "state": { "id": "job-7", "name": "nightly", "status": null }
}
```

- `operation.id` identifies the work. `poll_after` suggests seconds until the next poll. The provider clamps it to 1–60 s and defaults to 2 s.
- `state` is optional on a pending create. It is a **partial state**: the provider keeps it, merged with known planned values, if the operation outlives `operation_timeout`, so Terraform tracks the object.
- The provider then calls `poll` with `operation` (`create`, `update` or `delete`), `operation_id`, and the same `config`, `planned`, `prior` and `private` as the original request. The gateway answers `202` with an `operation` while the work continues, and `200` with the final result when it is done. A finished `create`/`update` follows the same state rules as a synchronous one. A finished `delete` returns an empty body, and `not_found` also counts as finished.
- An operation that fails returns an error response from `poll`.

If an operation does not finish within the provider's `operation_timeout` (default 20 minutes):

| Operation | What the provider does |
|---|---|
| `create` | If a partial state with the object's identity is available, it saves it (Terraform marks the resource tainted) and records the operation. The next refresh polls again and stores the final state. Without a partial state, the user is told to import the object once it exists. |
| `update` | It keeps the prior state and records the operation. The next refresh polls again and stores the result. |
| `delete` | The apply fails, and the resource stays in state. Running destroy again repeats the delete, which must be safe for an object already being deleted. |

### Natural-key recovery

A type can declare `lifecycle.natural_key`: required attributes that together uniquely identify an instance, such as a bucket name. If a `create` request reaches the gateway but its response is lost, the provider cannot know whether the object exists. For these types it calls `lookup` with the original `config` and `planned`:

- **Found:** the gateway returns the instance's full state, and the provider adopts it with a warning instead of creating a duplicate. The returned state must keep every known planned value, as for `create`.
- **`not_found`:** the provider retries the create once.

The gateway **must** enforce uniqueness of the natural key, by answering `conflict` to a second create with the same key. Otherwise a slow original request and the retry could both succeed.

### Eventual consistency

A type can declare `lifecycle.read_after_write` (a Go duration up to `10m`, such as `"30s"`). When a `read` within that window after a create or update returns `not_found`, the provider retries with backoff until the window ends, instead of concluding the object was deleted.

### Data source read

Request: `{"protocol", "contract", "request_id", "deadline", "config", "unknown_paths"}`. Response: `{"state": {...}}`. Configured values must be returned unchanged.

## Errors

Error responses use a non-2xx status and this body:

```json
{
  "diagnostics": [
    {
      "severity": "error",
      "code": "invalid_argument",
      "summary": "Widget name already in use",
      "detail": "A widget named \"a\" already exists in eu-west (id wdg-…). Import it instead.",
      "path": "/name"
    }
  ],
  "retry_after": 5
}
```

`path` is a JSON Pointer. The provider attaches the diagnostic to that attribute in Terraform's output.

| Code | HTTP status | Provider behaviour |
|---|---|---|
| `not_found` | 404 | `read` removes the resource from state. `delete` succeeds. Otherwise it is an error. |
| `conflict` | 409 | error |
| `incompatible_contract` | 409 | error explaining how to adopt or restore the contract |
| `invalid_argument` | 400 | error, attached to `path` |
| `unauthenticated` | 401 | error |
| `permission_denied` | 403 | error |
| `rate_limited` | 429 | retried (see below) |
| `unavailable` | 503 | retried |
| `unsupported` | 501 | error |
| `internal` | 500 | error, never retried |
| `contract_violation` | 500 | error, never retried, attached to `path`. The gateway's result broke the Link contract (an invalid value, or a changed planned value). The `detail` names the differing element and, unless sensitive, the planned and returned values. |

Routing and transport errors use the same body:

| Situation | Status | Code |
|---|---|---|
| Unknown Link, or a path that is not a TerraLink route | 404 | `unsupported` |
| Unknown resource or data source type, or an operation the type does not support | 501 | `unsupported` |
| Wrong HTTP method (with an `Allow` header) | 405 | `unsupported` |
| Request body over the gateway's limit | 413 | `invalid_argument` |
| `GET …/schemas/{digest}` for a digest that is not served | 404 | `not_found` |

The provider relies on the `code`, not only the status. A `404` with `unsupported` therefore never removes a resource from state.

## Retries

- `read`, `update`, `delete`, `handshake` and data source reads are retried on transport failures (including lost responses), and on `rate_limited` and `unavailable`.
- `create` is retried only when the request provably was not processed (a connection failure before sending, or `rate_limited`/`unavailable`), **unless** the type declares `lifecycle.idempotent_create`. In that case every transient failure is retried with the same `Idempotency-Key`.

- `poll` and `lookup` are retried like `read`.

Backoff starts at 500 ms, doubles with jitter up to 10 s, and honours `Retry-After` up to 60 s. The provider never follows redirects for these calls. Cancelling Terraform (Ctrl-C) stops in-flight requests and backoff immediately.
