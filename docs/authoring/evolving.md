# Evolving a Link

Users run your Link through a pinned contract, recorded in their `.terralink.cache` or in a `digest` pin. A new version reaches them only when they adopt it on purpose. This guide explains how to change a Link without breaking them when they do.

## Versions and contracts

- The contract is the digest of the canonical definition **without its documentation** ([ADR 0013](../architecture/adr/0013-digest-excludes-docs.md)). Any change to types, attributes, flags, validators, defaults, identity, lifecycle, migrations or `link.version` produces a new contract. A documentation-only change (descriptions, examples, deprecation messages, the Link name, summary and long description) keeps the digest.
- Documentation-only changes need no new version and no second contract: deploy them, and pinned projects pick up the new text when their `.terralink.cache` entry is refreshed (`TERRALINK_REFRESH`). The committed cache file shows the text change in review.
- `link.version` names the contract. Use semantic versioning:
  - minor for compatible additions;
  - major for breaking changes;
  - patch for behaviour fixes that keep the contract compatible.
- A gateway can serve several contracts at once. Pass every supported `*link.Frozen` to `gateway.New`, and keep old contracts until no project uses them. The gateway routes each request by the digest it carries. A gateway that has dropped a contract answers `409 incompatible_contract`, and the user is told how to adopt a supported one.

## Check every change with `terralink diff`

```sh
terralink diff schemas/foo.v1.0.0.json schemas/foo.v1.1.0.json
```

```text
foo 1.0.0 (sha256:243c2fdb193e…) → 1.1.0 (sha256:885513e8c9e5…)

WARNING  resources.widget.attributes.size: default changed from 1 to 2: instances that do not set it plan an update
INFO     resources.widget.attributes.labels: attribute added
```

The command exits with status 1 when it finds breaking changes, or with `--fail-on warning`, also for warnings. Run it in CI against the last released definition. `--json` produces machine-readable output.

| Change | Level | Why |
|---|---|---|
| Add a type, an optional attribute, or a data source | info | Nothing existing changes. |
| Loosen validation, make a required attribute optional | info | Existing configurations still validate. |
| Add or remove `keep_prior`, or change its `unless_changed` | info | Plans only get less or more noisy. |
| Change a default, tighten validation, add `replace_on_change`, drop `update`, remove `sensitive`, add or remove `lifecycle.detach_on_delete` | warning | Existing configurations keep working, but plans show new diffs or replacements, or values become visible. |
| Remove a configurable attribute, add a required one, change a type, change identity, drop `import`, remove a type or data source | breaking | Configurations, state or imports stop working. |
| Breaking changes without a new major version | breaking | Users read the version to decide whether to review. |

## Changing state shape: migrations

When an attribute is renamed or removed, existing state still has the old shape. Increase `schema_version` and declare what to do:

```json
"schema_version": 2,
"migrations": [
  { "from": 0, "ops": [ { "rename": { "from": "title", "to": "name" } } ] },
  { "from": 1, "ops": [ { "drop": { "attribute": "legacy" } },
                        { "set_default": { "attribute": "size", "value": 1 } } ] }
]
```

Terraform asks the provider to upgrade old state. TerraLink applies every migration from the stored version to the current one, then validates the result. Configurations that use the old name still need updating, which is why `terralink diff` reports renames as breaking.

There is no migration that converts types. To change a type, add a new attribute, deprecate the old one, and remove the old one in a later major version.

## Removing things

1. **Deprecate** the type or attribute with `deprecation` (`message`, `since`, `replacement`, `removal_after`). Terraform shows a warning on every plan that uses it.
2. **Tombstone** a type with `removed`. Existing instances can still be read and destroyed, but create, update and import fail with your message.
3. **Delete** the type only in a later major version, once users have destroyed their instances or forgotten them with `removed` blocks or `terraform state rm`. Terraform cannot read state for a type that no longer exists.

## Newer Terraform features

| Feature | Terraform | How a Link uses it |
|---|---|---|
| Write-only attributes | 1.11+ | `write_only` on an attribute. Older Terraform rejects configurations that set it, with "WriteOnly Attribute Not Allowed". |
| Resource identity and import by identity | 1.12+ | Automatic for types whose identity attributes are immutable. Older Terraform ignores it. |
| `moved` blocks across type names | 1.8+ | Lets users change their `prefix` without replacing anything. |

Adding a write-only attribute is a compatible change. Users on older Terraform only hit the error if they set it.

## Newer TerraLink features

Definitions that use `keep_prior` or `lifecycle.detach_on_delete` need provider 0.2.0 or later. Older providers reject them as unknown fields, because definitions are parsed strictly. To keep users of older providers working, serve the previous contract next to the new one until they upgrade.
