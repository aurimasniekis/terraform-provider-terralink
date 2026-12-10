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
