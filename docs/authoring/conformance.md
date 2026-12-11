# Conformance

`terralink conformance` tests a running gateway against protocol v1 from the outside. It speaks HTTP only, so it works for gateways in any language, not only those built with the Go SDK.

```sh
# From a checkout of the repository:
go build -o terralink ./cmd/terralink

./terralink conformance \
  --endpoint https://foo.staging.example.com \
  --link foo \
  --fixtures conformance.json \
  -H 'Authorization: Bearer ${FOO_API_TOKEN}'
```

- `--link foo` fetches the definition from the gateway's schema endpoint. `--schema foo.schema.json` uses a file instead, which is the right choice if the gateway does not host its schema.
- `-H` adds a header and may be repeated. `${VAR}` in the value is expanded from the environment, which keeps credentials out of shell history. Header values are never printed.
- The exit status is non-zero if any check fails.
- Everything the suite creates is deleted at the end of the run, even when a check fails or the run is cancelled. A delete that fails is listed in its own "Cleanup failures" section with the object's identity, and makes the exit status non-zero. If a create response has no identity, the suite reports that it cannot clean up, and the object may need removing by hand.

::: warning
Lifecycle checks create, update, import and delete real objects. Point the suite at a test environment.
:::

## What it checks

| Area | Checks |
|---|---|
| Discovery | `/.well-known/terralink` lists the Link and the contract (skipped if not served) |
| Schema | The schema endpoint serves a valid definition (skipped if not served) |
| Handshake | Accepts the contract under test, and rejects an unknown digest with `409 incompatible_contract` |
| Errors | Unknown Link → `404` with diagnostics; malformed JSON and unknown request fields → `400 invalid_argument` |
| Each resource with a fixture | Rejects an unknown contract; create returns a state that conforms to the schema and keeps every planned value; an idempotent create retried with the same key returns the same instance; `lookup` finds the instance by natural key; read returns it with unchanged identity and stable attributes; update keeps planned values, including the prior value of unconfigured `keep_prior` attributes, planned as the provider plans them; write-only attributes are null in every returned state (create, update, read, import, lookup), and the report names an offending attribute without printing its value; import by identity; delete; read after delete is `not_found` (skipped for `lifecycle.detach_on_delete` types, whose instance the report lists as left in place by design); deleting again succeeds or is `not_found` |
| Each data source with a fixture | The state conforms and keeps configured values |
| Asynchronous types | Pending operations answer `202` with an `operation`, and polling finishes them |

## Fixtures

Fixtures give the configuration for each type. Without a fixture, a type only gets the routing and contract checks.

```json
{
  "resources": {
    "widget": {
      "create": { "name": "conformance", "region": "eu-west" },
      "update": { "name": "conformance-renamed", "region": "eu-west" }
    }
  },
  "data_sources": {
    "widget": { "config": { "id": "${widget.id}" } }
  }
}
```

- Values are configuration as a user would write it. The suite plans them as the provider does, applying defaults and marking computed attributes unknown.
- `"${<resource type>.<attribute>}"` refers to an attribute of an instance the suite created, for example a data source that looks up a created resource.
- `update` is skipped for types without `lifecycle.update`.
- A [write-only](./schema.md#write-only-attributes) attribute goes in the fixture like any other value. The suite sends it in `config` only, and `planned` and `prior` hold null, as Terraform does.

## In Go tests

The suite is the Go package `sdk/conformance`. `linktest.Conformance` runs it inside `go test` against your router and middleware:

```go
func TestConformance(t *testing.T) {
    frozen, _ := mylink.New(store)
    h := myRouter(gateway.MustNew([]*link.Frozen{frozen}))
    linktest.Conformance(t, h, "/terraform", frozen, fixtures, map[string]string{"X-Api-Key": "test"})
}
```

TerraLink's own tests use it too. They run it against the Foo and Platform reference gateways, against every framework mount in `sdk/adapters`, against a test Link with asynchronous, natural-key and eventually consistent types, and against deliberately broken gateways, to prove that it catches them.
