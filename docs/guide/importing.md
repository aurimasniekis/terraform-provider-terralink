# Importing existing objects

Objects that already exist in a service can be brought under Terraform management, as with any provider. A Link type supports import when its definition enables it (`lifecycle.import`). Its generated reference page has an **Import** section that shows the expected ID.

## Import by ID

The import ID is passed to the Link's gateway unchanged, so its format is up to the Link. Foo Link uses the widget ID, for example `wdg-0123456789ab`. The type's reference page and editor hover documentation describe it.

With an `import` block (Terraform 1.5 and later), which is reviewable in a plan:

```hcl
import {
  to       = tl_foo_widget.api
  id       = "wdg-0123456789ab"
  provider = tl.foo_eu   # when you use aliases
}

resource "tl_foo_widget" "api" {
  provider = tl.foo_eu
  name     = "api"
  region   = "eu-west"
}
```

Or from the command line:

```sh
terraform import tl_foo_widget.api wdg-0123456789ab
```

`terraform plan -generate-config-out=generated.tf` also works. Terraform writes a resource block from the imported state, using the attributes in the Link's schema.

::: warning Fix the provider line in generated configuration
Terraform (verified with 1.17) writes `provider = terralink` into the generated block, after the provider's type, but your configuration calls the provider `tl`, its [type prefix](../introduction/concepts.md#type-prefix). Delete that line, or change it to your local name, for example `provider = tl` or `provider = tl.foo_eu`. Otherwise the next run looks for a provider named `terralink` that your configuration does not declare.
:::

If the object does not exist, the error says so and repeats the expected format:

```tfplan
Error: Cannot import tl_foo_widget

Foo Link reports that no object has the ID "wdg-missing".

Expected import ID: the widget ID, for example wdg-0123456789ab
```

## Import by identity

With Terraform 1.12 or later, types whose identifying attributes can never change are also exposed as Terraform **resource identity**. You can then import with the identity attributes instead of an import ID string:

```hcl
import {
  to       = tl_foo_widget.api
  identity = { id = "wdg-0123456789ab" }
}
```

A type qualifies when every identity attribute is either a stable computed value, such as a server-assigned `id`, or a required attribute that forces replacement. The generated reference page shows an "import by identity" example only for types that qualify. Older Terraform versions ignore resource identity and keep importing by ID.

## After importing

- Run `terraform plan`. If your configuration differs from the object, the plan shows the differences, as for any provider.
- Imported resources record the current contract in `terralink_contract`.
- Sensitive attributes, such as Foo Link's `token`, are imported into state like any other value. [Write-only](../authoring/schema.md#write-only-attributes) attributes cannot be read back, so they are null after import until you set them.
