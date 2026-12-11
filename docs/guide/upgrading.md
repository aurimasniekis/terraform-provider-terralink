# Upgrading

There are two independent things to upgrade: the **TerraLink provider**, which is versioned in `required_providers`, and each **Link contract**, which is pinned in `.terralink.cache` or by a `digest`.

## Adopting a new Link version

A Link owner publishes a new definition. Your project keeps using the contract it recorded until you adopt the new one:

1. Read the Link's changelog, or run `terralink diff` on the old and new definitions.
2. Adopt the new contract:
   - **pinned source:** update the `digest` in `terralink.hcl`;
   - **unpinned source:** run once with `TERRALINK_REFRESH=<link id>`, for example `TERRALINK_REFRESH=foo terraform plan`.
3. Review the plan. Diffs come from the new definition, for example a changed default. From now on, every request carries the new contract. `terralink_contract` records the contract that last planned a change to each resource, so it changes only on resources that are updated.
4. Apply. Then commit the updated `.terralink.cache` and `terralink.hcl`.

A saved plan made with the old contract cannot be applied after the switch. Terraform reports an inconsistent final plan instead of applying it. Plan again.

If the gateway has stopped serving your contract, every operation fails with `incompatible_contract`. Adopt a contract it serves, as above.

## Upgrading the provider

Change the version constraint in `required_providers`, run `terraform init -upgrade`, and plan. Provider releases do not change Link contracts. Release notes call out anything that affects plans.

With Terraform 1.12 or later, the provider records resource identity for eligible types. Existing state gains it on the next refresh.

## From 0.1.x to 0.2.0

Version 0.2.0 changes how the contract digest is computed, so every project that pins or caches a Link has to adopt it once.

1. **Every digest changes once.** The digest no longer covers documentation ([ADR 0013](../architecture/adr/0013-digest-excludes-docs.md)). Upgrade the provider, then:
   - re-pin: replace each `digest` in `terralink.hcl` with the Link's new digest;
   - refresh the cache once with `TERRALINK_REFRESH=all terraform plan`, then commit `.terralink.cache` and `terralink.hcl`.

   Until you do, a pinned Link no longer matches its digest. Saved plans made with 0.1.x cannot be applied after the switch. Plan again.
2. **Gateways in other languages implement the contract form.** The digest a gateway reports must be computed from the contract form (the document without descriptions, examples, deprecation messages and the Link name, summary and long description). Use the updated canonical vectors to check. Go gateways get it by updating the SDK to v0.2.0.
3. **`keep_prior` and `lifecycle.detach_on_delete` need provider 0.2.0 or later.** A Link definition that uses either field fails to load on 0.1.x with a hint to upgrade. Upgrade the provider before adopting such a Link version.
4. **New error code `contract_violation`.** SDK gateways answer with it (HTTP 500, never retried) when a handler's result breaks the contract: an unknown attribute, a wrong type, a null required value or a changed planned value. The SDK used `internal` for these before, so update any alert or client logic that matches `internal` for this case.
5. **Stricter conformance.** `terralink conformance` and `linktest.Conformance` now fail a gateway that returns a value for a write-only attribute (in any response), that changes a `keep_prior` value on update, or that leaves objects behind (cleanup failures fail the run). Run your Link's conformance suite after updating the SDK and fix what it reports.

## Changing the type prefix

To rename `tl_foo_widget` to `acme_foo_widget`:

1. Set `prefix = "acme"` in the `terralink` block of `terralink.hcl`, and rename the `required_providers` entry and the provider blocks to `acme`.
2. Rename the resources in your configuration, and add a `moved` block for each one (Terraform 1.8 or later):

   ```hcl
   moved {
     from = tl_foo_widget.a
     to   = acme_foo_widget.a
   }
   ```

3. Plan. It must show moves only, with no replacements.

## Importing by identity

With Terraform 1.12 or later, types with an immutable identity can be imported without knowing their import ID format:

```hcl
import {
  to       = tl_foo_widget.a
  identity = { id = "wdg-0123456789ab" }
}
```
