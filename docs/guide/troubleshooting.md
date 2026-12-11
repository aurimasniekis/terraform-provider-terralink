# Troubleshooting

Every TerraLink error names the Link, its version and contract digest, and a request ID for gateway errors. Give these to the Link owner when reporting a problem.

## "Failed to load plugin schemas … TerraLink could not load Link definitions"

The provider could not build its snapshot, so it exposes **no** Link types. It never exposes a partial set. The message explains the cause. Common causes:

| Cause | Fix |
|---|---|
| Source unreachable or returning an error | Check the URL and network. With a committed `.terralink.cache` and an unchanged source and pin, no fetch is needed. |
| `digest` pin mismatch | The source now serves different definitions. Ask the Link owner, or update the pin deliberately. |
| `link.id` in the document differs from the block label | Use the Link's real id as the label. |
| `TERRALINK_OFFLINE=1` or `TERRALINK_CACHE=readonly` with no cache entry | Run once without these settings to record the entry, then commit `.terralink.cache`. |
| `env("NAME")` used in `headers` but `NAME` is unset | Export the variable. It is only needed when a fetch actually happens. |
| Invalid definitions | The message lists each problem by path. Report it to the Link owner. |

## "Invalid resource type" for a Link type

Terraform reports this before it contacts the provider. Check that:

1. The type uses the configured prefix: the default gives `tl_foo_widget`, and `prefix = "acme"` gives `acme_foo_widget`.
2. The `required_providers` local name equals the prefix:
   ```hcl
   required_providers {
     tl = { source = "aurimasniekis/terralink" }
   }
   ```
3. The Link and type exist in the definitions: `terraform providers schema -json | jq '.provider_schemas[].resource_schemas | keys'`.

## "Cannot use Foo Link at …: incompatible Link contract"

The gateway at `endpoint` does not serve the contract your project uses. TerraLink never adopts a different schema at runtime. Either:

- ask the Link owner to keep serving your contract (gateways can serve several), or
- adopt the new definitions explicitly: update the `digest` pin or run with `TERRALINK_REFRESH=<link>`, review the plan, and commit the updated `.terralink.cache`.

## "Provider produced inconsistent final plan" mentioning `terralink_contract`

The definitions changed between `terraform plan -out` and `terraform apply`: the cache was refreshed, or the pin or source changed. Run `terraform plan` again to review the changes under the new contract.

## "… changed a planned value" (error code `contract_violation`)

The Link gateway returned a state that differs from what Terraform planned, or a state that does not match the Link's schema. This is a bug in the gateway, not in your configuration. The error is attached to the differing attribute, and its detail names the JSON Pointer of the deepest differing element and both values, for example:

```text
Error: Foo changed a planned value
  with foo_rule.example, on main.tf line 3, in resource "foo_rule" "example":
  After create of foo_rule, the gateway changed a planned value at /rules/0/priority: planned null, returned "high".
  Error code: contract_violation
```

Values of sensitive and write-only attributes are never printed (a sensitive value shows as `(sensitive value)`), and a whole list, map or set is printed up to 2 KiB. Send the pointer and values to the Link's owner: the gateway must store configured values exactly as given, and fill in only attributes Terraform reported as unknown.

## "… uses a provider configuration for another Link"

Each provider configuration serves one Link. Add an alias with the right `link` and select it with `provider = tl.<alias>`.

## "Create outcome unknown for …"

The connection failed after the create request was sent. The object may exist. TerraLink does not retry such creates unless the Link supports idempotency keys, because a retry could create a duplicate. Check the service, then either `terraform import` the object or run `apply` again.

## A Link type disappeared and Terraform fails reading state

Terraform cannot read state for a resource type that no longer exists. Ask the Link owner to restore it as a `removed` tombstone, which allows destroy, or pin the previous contract until the resources are migrated with `moved` blocks or `terraform state rm`.

## Generated configuration says `provider = terralink`

`terraform plan -generate-config-out` names the provider by its type, `terralink`, but your `required_providers` local name is the [prefix](../introduction/concepts.md#type-prefix), `tl` by default. The next run then fails, typically with *Inconsistent dependency lock file*. Delete the `provider` line from the generated block, or set it to your local name or alias. See [Importing](./importing.md).

## Logs

Run with `TF_LOG=INFO` or `TF_LOG_PROVIDER=DEBUG`. TerraLink logs:

- each frozen Link with its version, digest and origin (`file`, `cache` or `fetched`);
- each provider configuration's Link, contract and endpoint.

Gateway errors include the request ID, which the gateway can look up in its own logs. Header values are never logged.
