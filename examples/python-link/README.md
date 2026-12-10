# Foo Link in Python

TerraLink is plain HTTP+JSON, so any language can implement a Link. This directory shows it: [`gateway.py`](gateway.py) is Foo Link (the same widgets as [`../foo-link`](../foo-link)) written as a single Python file that uses only the standard library. It does not use the Go SDK.

It reuses the existing definition document, [`../foo-link/schemas/foo.schema.json`](../foo-link/schemas/foo.schema.json). It computes that document's contract digest itself and gets the same `sha256:0ea5…` as the Go gateway.

> [!WARNING]
> This is a reference, not production code. Widgets live in memory and are lost when the process stops. The tokens are static, there is no TLS, and `http.server` is not a hardened production server. Use it to learn the protocol or to compare against your own implementation.

| File | What it is |
|---|---|
| `gateway.py` | The gateway: canonical JSON and digest, request decoding, the widget handlers, HTTP routing and bearer-token auth |
| `test_canonical.py` | Checks the canonical form and digest against the shared [test vectors](../../docs/public/schemas/canonical-vectors.json) |

## Run it

Requires Python 3.9 or later. Run from the repository root:

```sh
FOO_API_TOKEN=dev-token python3 examples/python-link/gateway.py --addr 127.0.0.1:8080
```

It prints the contract it serves and the address, for example:

```text
serving foo 1.0.0 (sha256:0ea55008132c6623c100ed63ec910b106f2344496136defbaad869d6dd4cb532) on http://127.0.0.1:8080
```

| Setting | Meaning |
|---|---|
| `--addr host:port` | Listen address (default `127.0.0.1:8080`). Port `0` picks a free port. |
| `--schema path` or `FOO_SCHEMA_FILE` | Definition document (default `../foo-link/schemas/foo.schema.json`, relative to the script) |
| `FOO_API_TOKEN` | Required. Bearer token for handshake and lifecycle calls. |
| `FOO_SCHEMA_TOKEN` | Optional. Bearer token for discovery and schema endpoints, which are public if it is unset. |

As in the Go [`foo-gateway`](../foo-link/cmd/foo-gateway/main.go), authentication is the service's own middleware. The protocol does not define it.

## Use it from Terraform

The Python gateway serves the same contract on the same address as the Go one, so the [`gateway-hosted`](../foo-link/terraform/gateway-hosted) configuration works unchanged. Follow steps 1 and 3 of the [Foo Link README](../foo-link/README.md): install the provider with `dev_overrides`, then:

```sh
cd examples/foo-link/terraform/gateway-hosted
export TF_VAR_foo_api_token=dev-token
terraform apply
```

Create, update, import, refresh and destroy all go through `gateway.py`.

## Tested by the conformance suite

[`../python_link_test.go`](../python_link_test.go) starts `python3 -I gateway.py` on a free port with a random token. It then runs the black-box [conformance suite](../../sdk/conformance) against it, with the same fixtures as the Go gateway's test. It also runs `test_canonical.py`. Both tests are skipped when `python3` is not on `PATH`.

```sh
go test -run Python -v ./examples/
```

To check only the digest implementation:

```sh
python3 -I examples/python-link/test_canonical.py
```

## What it implements

| Protocol point | Where in `gateway.py` |
|---|---|
| Contract digest: [canonical JSON](../../docs/reference/canonical-json.md) (RFC 8785 subset), with the accepted-input rules (duplicate keys, integers only, unpaired surrogates, depth, size) | section 1 |
| Error envelope `{"diagnostics": [...]}` with the code-to-status table | section 2, `ProtocolError` |
| Unknown request fields and values that do not match the schema's types are rejected with `400 invalid_argument` | section 2, `check_fields`, `check_object` |
| Widget create, read, update, delete and import, and the widget data source | section 3 |
| Discovery, schema hosting (`/schema` and `/schemas/{digest}`), handshake, routing; unknown digest is `409 incompatible_contract` | section 4, `Gateway.route` |
| `X-Request-Id` echo, `Terralink-Contract` and `ETag` on schema responses | section 4, `Handler` |

What it leaves out:

- `poll` and `lookup` answer `501 unsupported`, because Foo Link declares neither `lifecycle.async` nor `lifecycle.natural_key`. It does not handle `Idempotency-Key` either, since Foo does not declare `idempotent_create`.
- Attribute validators (`pattern`, `one_of`, ranges) are not enforced. The provider checks them before it calls the gateway, and the Go SDK gateway does not re-check them either.
- The request `deadline` is ignored.
- The definition document is checked only against the canonical-JSON input rules, not against the full schema rules that the Go SDK's `schema.Validate` applies. Serve a document that the Go tooling (`foo-export`, `schema.Parse`) accepts.
- It does not validate its own responses. The Go SDK checks handler results against the schema, but here the handlers are trusted.
