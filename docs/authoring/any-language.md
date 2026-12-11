# Implementing a Link in any language

The Go SDK is a convenience, not a requirement. Protocol v1 is plain HTTP and JSON, so any language and web framework can serve a Link. The [protocol reference](../reference/protocol.md) defines it, and it is also published as machine-readable files:

| | |
|---|---|
| [`terralink.openapi.v1.json`](/schemas/terralink.openapi.v1.json) | OpenAPI 3.1: every endpoint, request and response |
| [`terralink.schema.v1.json`](/schemas/terralink.schema.v1.json) | JSON Schema for Link definitions |
| [`canonical-vectors.json`](/schemas/canonical-vectors.json) | Test vectors for the canonical form and digest |

::: tip Proven, not promised
[`examples/python-link`](https://github.com/aurimasniekis/terraform-provider-terralink/tree/main/examples/python-link) implements Foo Link in a single Python file that uses only the standard library and no TerraLink code. Every test run starts it and runs the same conformance suite as the Go gateway (17 of 17 checks pass) and the canonical-form vectors against it. It has also been driven through `terraform apply`, update, import and destroy. The excerpts below come from it.
:::

## What you need to build

1. **A definition document** that describes your resources. Write it by hand, generate it from your own models, or produce it with any tool. It must validate against the [schema format](./schema.md). Check it with `terralink validate`.
2. **The contract digest.** This is SHA-256 over the canonical form of the document without its documentation (the [contract form](../reference/canonical-json.md#contract-form)). Compute it at startup and check it against the [test vectors](/schemas/canonical-vectors.json).
3. **The endpoints**, mounted wherever you like:

| Endpoint | Required? |
|---|---|
| `POST /terralink/v1/links/{link}/handshake` | Yes |
| `POST /terralink/v1/links/{link}/resources/{type}/{create,read,update,delete}` | Yes, for each resource |
| `POST …/resources/{type}/import` | If `lifecycle.import` |
| `POST …/resources/{type}/poll` | If `lifecycle.async` |
| `POST …/resources/{type}/lookup` | If `lifecycle.natural_key` |
| `POST /terralink/v1/links/{link}/data-sources/{type}/read` | Yes, for each data source |
| `GET /terralink/v1/links/{link}/schema`, `GET /.well-known/terralink` | Optional: to host the definition yourself |

## The contract digest

The digest is what the provider and gateway agree on. Canonicalization is an [RFC 8785](https://www.rfc-editor.org/rfc/rfc8785) subset that avoids the hard part (floating-point formatting) by allowing only integers. In Python it is a few lines:

```python
def canonical(v):
    if isinstance(v, dict):
        keys = sorted(v, key=lambda k: k.encode("utf-16-be"))  # sort by UTF-16 code units
        return "{" + ",".join(canonical(k) + ":" + canonical(v[k]) for k in keys) + "}"
    if isinstance(v, list):
        return "[" + ",".join(canonical(x) for x in v) + "]"
    return json.dumps(v, ensure_ascii=False)  # str, int, true/false/null

def digest(doc):
    # contract_form removes the documentation members listed in the spec
    return "sha256:" + hashlib.sha256(canonical(contract_form(doc)).encode("utf-8")).hexdigest()
```

The digest covers the [contract form](../reference/canonical-json.md#contract-form): the document without its documentation members, removed by position. The Python example's `contract_form` is about 40 lines.

Input documents must also follow the [accepted-input rules](../reference/canonical-json.md#accepted-input): no duplicate keys, integers within ±(2^53−1), no unpaired surrogates, limits on depth and size. The vectors cover each rule. If your digest for Foo Link's definition is `sha256:243c2fdb…eb1b`, you have it right.

## A walk through the protocol

These are real exchanges with the Python gateway. The provider sends JSON with `Content-Type: application/json`, the headers your users configure, an `X-Request-Id`, and a `Terralink-Contract` header carrying the digest.

### Handshake

Each provider configuration starts with a handshake that names the exact contract it froze:

```http
POST /terralink/v1/links/foo/handshake

{"protocol": "1", "contract": {"link": "foo", "version": "1.0.0", "digest": "sha256:243c2fdb…eb1b"}}
```

```json
{"protocol": "1", "contract": {"link": "foo", "version": "1.0.0", "digest": "sha256:243c2fdb…eb1b"}}
```

If you do not serve that contract, answer `409` and list what you do serve. The provider never switches contracts at runtime. It shows your message to the user:

```json
{"diagnostics": [{"severity": "error", "code": "incompatible_contract",
  "summary": "Link \"foo\" contract sha256:0000… is not served by this gateway",
  "detail": "Served contracts: 1.0.0 (sha256:243c2fdb…eb1b)."}]}
```

### Create

The provider sends the configuration, the planned state, and the paths whose values are unknown, which your service decides:

```http
POST /terralink/v1/links/foo/resources/widget/create

{"protocol": "1", "contract": {…}, "request_id": "r1",
 "config":  {"name": "api", "region": "eu-west", "size": 3, "tags": null},
 "planned": {"id": null, "name": "api", "region": "eu-west", "size": 3, "tags": null,
             "created_at": null, "token": null},
 "unknown_paths": ["/id", "/created_at", "/token"]}
```

Return the **full** state. Every known planned value comes back unchanged, and only the unknown paths are filled in:

```json
{"state": {"id": "wdg-eb5b9f0ccd05", "name": "api", "region": "eu-west", "size": 3, "tags": null,
           "created_at": "2026-12-10T15:07:22Z", "token": "3e786b54e02a0e1d89b75c8718c70a68"}}
```

```python
def widget_create(planned):  # abridged: locking and the duplicate-name check omitted
    # Known planned values come back unchanged; only the unknown ones
    # (id, created_at, token) are filled in here.
    w = {"id": "wdg-" + secrets.token_hex(6), "name": planned.get("name"),
         "region": planned.get("region"), "size": planned.get("size"), "tags": planned.get("tags"),
         "created_at": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
         "token": secrets.token_hex(16)}
    widgets[w["id"]] = w
    return w
```

### Read, update, delete, import

- **read** gets `prior` (and `private`), and returns the object's current full state. If it no longer exists, answer `404` with code `not_found`, and Terraform removes it from state:

  ```json
  {"diagnostics": [{"severity": "error", "code": "not_found", "summary": "widget wdg-gone does not exist"}]}
  ```

- **update** gets `config`, `planned`, `prior` and `unknown_paths`. The same rule applies: return planned values unchanged.
- **delete** gets `prior`. Answer `{}` or an empty body with any 2xx status. Deleting an object that is already gone should succeed, or answer `not_found`.
- **import** gets `import_id`, in whatever format you document, and returns the full state.

### Errors

Every error is a non-2xx status with a `diagnostics` array. `code` drives the provider's behaviour, and `path` (a JSON Pointer) attaches the message to the attribute in the user's configuration:

```json
{"diagnostics": [{"severity": "error", "code": "invalid_argument",
  "summary": "Widget name already in use",
  "detail": "A widget named \"api\" already exists in eu-west (id wdg-…). Import it instead of creating a duplicate.",
  "path": "/name"}]}
```

The [error table](../reference/protocol.md#errors) lists every code. Use `unavailable` or `rate_limited`, with `Retry-After`, for transient failures. The provider retries them safely.

## Rules that are easy to miss

- **Reject what you don't understand.** Unknown request fields, with names matched exactly, data after the JSON body, and values of the wrong type get `400 invalid_argument`. The conformance suite checks this.
- **Check the contract on every call,** not only on the handshake: the protocol version, `contract.link`, and the digest.
- **Numbers are exact.** Decode JSON numbers without going through a float, for example with Python's `Decimal` or Java's `BigDecimal`. `number` attributes have arbitrary precision.
- **Sets are arrays in any order,** and `null` means null. Unknown values arrive as `null` and are listed in `unknown_paths`. Only those may be filled in.
- **Write-only attributes** arrive only in `config`. Never return them in state.
- **Authentication is yours.** Answer `401 unauthenticated` or `403 permission_denied` with a diagnostics body, so users see a useful message.

## Check your implementation

Run the black-box conformance suite against a running gateway. It speaks only HTTP, so it doesn't care what language the gateway is written in:

```sh
go install github.com/aurimasniekis/terraform-provider-terralink/cmd/terralink@latest

terralink conformance \
  --endpoint http://127.0.0.1:8080 \
  --link foo \
  --fixtures fixtures.json \
  -H 'Authorization: Bearer ${FOO_API_TOKEN}'
```

It checks routing, error envelopes, contract handling, the whole lifecycle with your fixtures, import, and asynchronous operations. See [Conformance](./conformance.md) for fixtures and every check. Run it in CI against a test deployment: it creates and deletes real objects.
