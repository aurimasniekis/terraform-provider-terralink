# Schema reference (`terralink.schema/v1`)

A Link's schema is a JSON document. The Go SDK generates it from `link.New` and `Resource` registrations, but any tool can produce it. Its identity is the **contract digest**: `sha256:` followed by the SHA-256 of the [RFC 8785](https://www.rfc-editor.org/rfc/rfc8785) canonical form of the document without its documentation members. Formatting, key order and documentation text do not affect the digest.

```json
{
  "format": "terralink.schema/v1",
  "link": { "id": "foo", "name": "Foo Link", "version": "1.0.0", "summary": "…" },
  "protocol": { "versions": ["1"] },
  "resources": { "widget": { "…": "…" } },
  "data_sources": { "widget": { "…": "…" } }
}
```

The structure is also published as a [JSON Schema](/schemas/terralink.schema.v1.json), and the digest rules are specified in [Canonical form and digest](../reference/canonical-json.md). A complete example is [`examples/foo-link/schemas/foo.schema.json`](https://github.com/aurimasniekis/terraform-provider-terralink/blob/main/examples/foo-link/schemas/foo.schema.json).

## Parsing rules

These rules apply to everyone, so every implementation computes the same digest:

- Valid UTF-8 JSON, at most 4 MiB and 64 levels deep. No duplicate keys, no trailing data, no unknown fields.
- Integers must be within ±(2^53−1). Decimal values, including `number` defaults, are **strings** (`"default": "0.25"`).
- At most 512 types per Link, 1024 attributes per type, and attribute nesting depth 16.

## `link`

| Field | Description |
|---|---|
| `id` | **Required.** `^[a-z][a-z0-9]{0,31}$`. Must equal the label in the user's `terralink.hcl`. |
| `name` | **Required.** Display name, for example "Foo Link". |
| `version` | **Required.** Semantic version of this contract. |
| `summary`, `description_md`, `homepage` | Documentation. |
| `support` | `{ "url", "contact" }` |
| `auth_notes_md` | How users get credentials for the provider block `headers`. |

## Resources

| Field | Description |
|---|---|
| `docs` | See [Documentation](#documentation). |
| `schema_version` | Integer state version. Increase it together with `migrations`. |
| `identity` | `{ "attributes": ["id"], "import_id_description": "…" }`. Attributes must be string or int64, and required or computed. |
| `lifecycle.update` | `true` if attributes can change in place. If `false`, any configurable change replaces the resource. |
| `lifecycle.import` | `true` to support `terraform import`. The handler must implement `Import`. |
| `lifecycle.idempotent_create` | The gateway honours `Idempotency-Key`, so creates may be retried safely. |
| `lifecycle.async` | Create, update and delete may finish asynchronously. See [asynchronous operations](../reference/protocol.md#asynchronous-operations). The Go handler must implement `link.Poller`. |
| `lifecycle.natural_key` | Required attributes that together uniquely identify an instance. They enable [recovery of creates whose response was lost](../reference/protocol.md#natural-key-recovery). The gateway must enforce uniqueness, and the Go handler must implement `link.Finder`. |
| `lifecycle.detach_on_delete` | Delete only detaches: it removes TerraLink's management (a link, an attachment, an ownership record), and the underlying object remains, so a read after delete may still find it. Destroy plans warn users, and the conformance suite skips its "read after delete is not_found" check. Needs provider 0.2.0 or later. |
| `lifecycle.read_after_write` | A Go duration, at most `10m`. Reads returning `not_found` this soon after a write are retried. See [eventual consistency](../reference/protocol.md#eventual-consistency). |
| `attributes` | Map of attribute name to [attribute](#attributes). Names match `^[a-z][a-z0-9_]*$`. `terralink_*` and Terraform meta-argument names are reserved. |
| `deprecation` | `{ "message", "since", "removal_after", "replacement" }`. Terraform shows a warning to users of the type. |
| `migrations` | Declarative state upgrades. See below. |
| `removed` | `{ "message", "since" }`: a tombstone. Existing state can still be read and destroyed, but create, update and import fail with the message. |

### Resource identity

With Terraform 1.12 or later, a type whose identity attributes can never change is exposed as Terraform **resource identity**. Users can then import with an `identity` instead of an import ID:

```hcl
import {
  to       = tl_foo_widget.a
  identity = { id = "wdg-0123456789ab" }
}
```

An identity attribute qualifies when it is a `stable` computed attribute, such as a server-assigned `id`, or a required attribute that forces replacement (`replace_on_change`, or every attribute of a type without `update`). Types with a mutable identity attribute keep working, but without resource identity.

Import by identity reads the object with a prior state that holds only the identity attributes. The gateway's `read` must therefore locate an object from those alone. The [conformance suite](./conformance.md) checks this.

### Migrations

```json
"schema_version": 2,
"migrations": [
  { "from": 0, "ops": [ { "rename": { "from": "title", "to": "name" } } ] },
  { "from": 1, "ops": [ { "drop": { "attribute": "legacy" } },
                        { "set_default": { "attribute": "size", "value": 1 } } ] }
]
```

Terraform calls the provider to upgrade old state. TerraLink applies every migration from the state's version up to the current one, in order, and then validates the result against the current schema.

## Data sources

Data sources have `docs`, `attributes` and `deprecation`. Configurable attributes are inputs, and computed attributes are outputs. Resource-only flags (`stable`, `keep_prior`, `replace_on_change`, `default`) are rejected.

## Attributes

| Field | Description |
|---|---|
| `type` | `string`, `bool`, `int64`, `number`, `list`, `set`, `map`, `object`, or `nested` |
| `element` | For `list`/`set`/`map`: element type spec, for example `{ "type": "string" }`. |
| `fields` | For `object`: map of field name to type spec. |
| `nesting`, `attributes` | For `nested`: `single`, `list`, `set` or `map`, plus nested attribute definitions. Each nested attribute has its own flags, validators and docs. |
| `required` / `optional` / `computed` | Combinations: `required`; `optional`; `computed`; `optional`+`computed` (the service fills a value when it is not configured). |
| `stable` | Computed only. The value never changes after creation (for example `id`), so plans show the known value instead of "known after apply". |
| `keep_prior` | `{}` or `{ "unless_changed": ["name", …] }`. Computed resource attributes only. While the attribute is not configured, update plans show its prior value instead of "known after apply"; with `unless_changed`, only while the listed attributes do not change. See [keeping prior values](#keeping-prior-values). Needs provider 0.2.0 or later. |
| `sensitive` | Redacted in plan output. Still stored in state. |
| `write_only` | The value is sent to the gateway in `config` on create and update, but is **never** stored in plan or state. Requires Terraform 1.11 or later; older versions reject configurations that set it. Only top-level, configurable, non-set attributes in resources qualify, with no default and no `replace_on_change`. See [write-only attributes](#write-only-attributes). |
| `replace_on_change` | Changing the value replaces the resource. |
| `default` | Static default for `optional`+`computed` attributes. Must match the type; for `number`, use a string. |
| `validators` | `min_length`, `max_length`, `pattern` (RE2), `one_of`, `one_of_docs`, `min`, `max`, `min_items`, `max_items`. Terraform enforces them at plan time. |
| `description`, `description_md`, `example` | Shown in editor hover, `terraform providers schema -json`, and generated docs. |
| `deprecation` | Attribute-level deprecation warning. |

### Keeping prior values

Terraform shows every unconfigured computed value as `(known after apply)` whenever anything else in the resource changes. For values the service chose once and keeps, that is noise. `keep_prior` tells the provider to plan the prior value instead:

```json
"tier":     { "type": "string", "optional": true, "computed": true, "keep_prior": {} },
"slug":     { "type": "string", "computed": true, "keep_prior": { "unless_changed": ["name"] } },
"revision": { "type": "int64",  "computed": true }
```

- **Service default** (`tier`): optional and computed with `keep_prior: {}`. A configured value always wins; when unset, the plan keeps what the service chose.
- **Derived value** (`slug`): computed with `unless_changed` listing what it is derived from. Renaming shows the slug as `(known after apply)`; other changes keep it.
- **Changes on every write** (`revision`): no flag.

Rules: resources only; top-level attributes only; the attribute must be computed; not together with `stable`, `default` or `write_only`; `unless_changed` names other top-level, non-write-only attributes, without duplicates or cycles. `keep_prior` does not make an attribute eligible for resource identity; only `stable` does.

Your gateway must return the planned value unchanged on update, as for any known planned value; returning another value is a contract violation. Create and replacement plans are unaffected: the value is unknown there.

One trade-off, the same as Terraform's own `UseStateForUnknown`: when a user removes a configured value from an optional+computed `keep_prior` attribute, the plan keeps the last value instead of going back to the service default. Users change it by configuring it. Don't use `keep_prior` on attributes where "unset" must mean "reset to default".

### Write-only attributes

Use write-only attributes for secrets that the service needs but Terraform should not keep, such as an initial password. Terraform cannot see a write-only value afterwards, so changing it alone plans nothing. Pair it with an ordinary version attribute that users bump to roll the secret:

```json
"password_wo":      { "type": "string", "optional": true, "sensitive": true, "write_only": true },
"password_version": { "type": "int64", "optional": true }
```

```hcl
resource "tl_db_user" "app" {
  name             = "app"
  password_wo      = var.password
  password_version = 2 # bump to send a new password
}
```

The handler reads the value from `req.Config`. Planned and prior values are always null, and the SDK clears it from returned state.

Send the value on create, and on update only when the version changes from one non-null value to another (`link.VersionChanged`). A change from null to a value, as after an import, only records the version. See [version-driven actions](./patterns.md#version-driven-actions).

### Free-form JSON

There is no "any" or free-form object type. Use a `string` attribute that users fill with `jsonencode(...)`, and return it exactly as received. See [Patterns](./patterns.md#free-form-objects-and-json).

## Documentation

Every level carries documentation that reaches users through Terraform tooling. The provider sets `Description` and `MarkdownDescription` from it.

```json
"docs": {
  "summary": "A Foo widget.",
  "description_md": "Manages a **widget**. Changing `region` replaces it.",
  "category": "Widgets",
  "examples": [ { "title": "Basic", "hcl": "resource \"tl_foo_widget\" \"x\" { … }" } ],
  "notes": [ { "kind": "warning", "md": "`token` is stored in state." } ],
  "see_also": ["https://foo.example.com/docs/widgets"]
}
```

Write examples with the default `tl_` prefix. `terralink validate` parses each example and checks the blocks for your own types: unknown, read-only or missing required arguments are errors. `terralink docs` rewrites examples to a project's prefix. Documentation is not part of the digest, so a documentation fix keeps the contract.
