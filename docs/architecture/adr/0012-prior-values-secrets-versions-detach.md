# ADR 0012: Prior values at plan time, once-returned secrets, version-driven actions and detaching deletes

**Status:** Accepted

## Context

A pilot service found four gaps in v0.1.0:

1. **Plan noise.** The plugin framework marks every unconfigured computed value `(known after apply)` whenever anything else in the resource changes. Service defaults (Optional+Computed values the user left unset), normalised values and derived values (a slug, a position) therefore appear to change on every update. `stable` only fits Computed-only values that never change, and it also makes an attribute eligible for resource identity, so it cannot be stretched to cover them.
2. **Secrets the service returns once.** A webhook signing secret is returned by create and never again. Authors had no documented home for it.
3. **Version-driven actions after import.** After an import, a configuration-only attribute such as `password_version` is null in state. The first apply sees null → 2 and rotates the secret or re-sends a write-only value, although the user only adopted the object.
4. **Resources that only detach.** Some resources adopt an existing object and, on delete, only remove the link to it. The conformance suite required "read after delete is 404", and users had no way to see that destroying such a resource leaves the object in place.

Every new behaviour must be opt-in, so a Link that does not use it plans exactly as before.

## Decision

### `keep_prior`: keep the prior value at plan time

A new resource attribute field:

```json
"tier":     { "type": "string", "optional": true, "computed": true, "keep_prior": {} },
"slug":     { "type": "string", "computed": true, "keep_prior": { "unless_changed": ["name"] } },
"revision": { "type": "int64",  "computed": true }
```

- `keep_prior: {}`: when the attribute is **not configured** and the plan would make it unknown, the provider plans the prior state value.
- `keep_prior.unless_changed: [names]`: the same, but only while every listed top-level attribute's planned value is fully known and equal to its prior value. Otherwise the attribute stays unknown, for example `slug` after a rename.
- Values that legitimately change on every write, such as `revision`, keep today's behaviour: no flag.
- The field is an object, not a bool, so it can grow later (for example a replacement rule) without another field.

**Rules**, all checked when a definition is loaded: resources only; top-level attributes only (set elements have no stable identity, so nested support needs its own design); the attribute must be computed (Computed-only or Optional+Computed); not together with `stable` (which already implies it), `default` (a default already makes the value known) or `write_only`; `unless_changed` names other top-level attributes of the same resource, without duplicates, none of them write-only (always null in a plan), and the `unless_changed` references among `keep_prior` attributes form no cycle. `keep_prior` attributes are not identity-eligible: only `stable` ones are.

**Provider.** The resource-level `ModifyPlan` applies the rule after the framework's attribute plan modifiers and before the `terralink_contract` logic:

```text
skip when the prior state is null (create, and the create half of a replacement) or the plan is null (destroy)
for each keep_prior attribute, in dependency order of unless_changed:
    configured (config value not null)        → keep the plan
    planned value already known               → keep the plan
    any unless_changed attribute not fully known or different from its prior value → keep the plan (unknown)
    otherwise                                 → plan the prior state value
```

It is resource-level rather than a per-type framework plan modifier because `unless_changed` must read sibling *planned* values, including other `keep_prior` results, and one implementation then covers every attribute type. A replacement is re-planned by Terraform with a null prior state, so all computed values are unknown, as for `stable`. `terralink_contract` is still compared after the loop, so a plan that only keeps prior values keeps the contract.

**Protocol.** No change. Values that used to be unknown become known planned values, and `unknown_paths` shrinks. Gateways already must return known planned values unchanged, so the SDK, the provider and the conformance suite enforce the new behaviour with their existing checks: a gateway that changes an unconfigured `keep_prior` value on update breaks the contract.

**Known trade-off** (the same as the framework's `UseStateForUnknown`): removing a previously configured Optional+Computed value from configuration keeps the last value instead of returning to the service default. To change it, configure it. A Link that needs "unset means reset" must not use `keep_prior` for that attribute.

**Tooling.** `docgen` notes "Keeps its previous value unless configured" (or "… unless `name` changes"). `terralink diff` reports adding or removing `keep_prior` as **info**: plans only get less or more noisy.

### Secrets returned once: a pattern and `link.CarryPrior`

No new schema flag. The documented pattern:

```json
"signing_secret": { "type": "string", "computed": true, "sensitive": true, "keep_prior": { "unless_changed": ["secret_version"] } },
"secret_version": { "type": "int64", "optional": true }
```

- Create returns the secret. Read and update return the prior value when the service returns none. The Go helper `link.CarryPrior(prior, state, names...)` fills null values in a handler's result from the prior state.
- `keep_prior` removes the plan noise; `unless_changed` makes a rotation (bumping `secret_version`) show the secret as `(known after apply)`.
- After an import the secret cannot be recovered and is null. Rotating it is the documented way to get a new one. State remains the only store: `sensitive` hides values in output, it does not protect state.

A provider-side `retain_prior` flag ("a null from the gateway keeps the prior value") was rejected: it gives `null` a second meaning on the wire for flagged attributes and needs exceptions in every consistency check, while the pattern needs one helper call.

### Version-driven actions: a stateless rule and `link.VersionChanged`

- An action driven by a version attribute fires on create, and on update only when the version changes **from one non-null value to another**. A change from null to a value only records the version.
- `link.VersionChanged(prior, planned, name)` reports exactly that. Gateways in other languages implement the same one-line rule.
- The rule needs no state and covers both import paths. Import by identity (Terraform 1.12+) never calls the gateway's import operation, so a marker the gateway set there would be missing.
- **Trade-off:** adding a version attribute for the first time to an existing, non-imported resource also only records it; the user bumps it once more to trigger the action. This is documented next to the write-only pattern.
- Rejected: a provider-side "imported" marker sent as a new request field. It needs a wire change, provider bookkeeping across the import, plan and apply processes of every supported Terraform version, and handling in every gateway, to remove one extra version bump in a rare case.

### `lifecycle.detach_on_delete`

A resource type flag, `"lifecycle": { "detach_on_delete": true }`:

- Delete removes TerraLink's management (a link, an attachment, an ownership record), but the underlying object stays, so a read after delete may still find it. Create may adopt an existing object; that needs no flag.
- **Protocol:** no change. Delete still answers success, `204` or `not_found`.
- **Provider:** delete is unchanged. A destroy plan carries a warning that destroying the resource only detaches it and the object remains.
- **Conformance:** for flagged types, "read after delete is not_found" is skipped with the reason `detach_on_delete`, and the report lists the instance as left in place by design. "Delete succeeds" and "deleting again succeeds or is not_found" still apply.
- **Tooling:** `docgen` adds a note to the resource page. `terralink diff` reports adding or removing the flag as a **warning**: what destroy does changes.
- Rejected: a conformance-only fixture option. It needs no format change, but users would never see the semantics in documentation or plans.

## Consequences

- Links that use none of these features plan, apply and validate exactly as before.
- `keep_prior` and `lifecycle.detach_on_delete` are part of `terralink.schema/v1`. Definitions that use them need a provider and SDK that know them; older versions reject them as unknown fields, because parsing is strict ([ADR 0007](./0007-canonical-digest.md)).
- The core of `keep_prior` runs in every update plan. A mistake there would surface as "Provider produced inconsistent final plan", so it is covered by acceptance tests on the full Terraform version and OS matrix, including replacement, import and a gateway that breaks the contract.
- Secrets returned once and version-driven actions are handler conventions with Go helpers, documented for any language. The provider and the protocol do not change for them.
