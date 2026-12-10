# terralink_foo_widget (Resource)

A Foo widget.

Manages a **widget** in the Foo service. Changing `region` replaces the widget.

> [!WARNING]
> `token` is sensitive but, like every Terraform attribute, it is stored in state. Protect your state backend.

## Example usage

### Basic widget

```hcl
resource "terralink_foo_widget" "example" {
  name   = "example"
  region = "eu-west"
  tags = {
    team = "platform"
  }
}
```

## Schema

### Required

- `name` (String) Display name, unique per region. Length between 1 and 64. Must match `^[a-z0-9][a-z0-9-]*$`.
- `region` (String) Region the widget lives in. Changing it replaces the widget. One of `eu-west`, `us-east`. Changing this forces a new object.

### Optional

- `size` (Number) Capacity units. Between 1 and 100. Defaults to `1`.
- `tags` (Map of String) Free-form labels.

### Read-Only

- `created_at` (String) Creation time (RFC 3339).
- `id` (String) Widget ID assigned by Foo.
- `token` (String) Access token generated for the widget. Sensitive: hidden in plan output, but stored in state.
- `terralink_contract` (String) Contract digest of the Link definition this instance was last created, updated or imported with. Added and managed by Terralink.

## Behaviour

- Exposes resource identity (`id`) to Terraform 1.12 or later.

## Import

Import ID: the widget ID, for example wdg-0123456789ab.

```hcl
import {
  to = terralink_foo_widget.example
  id = "<import ID>"
}
```

```shell
terraform import terralink_foo_widget.example '<import ID>'
```

With Terraform 1.12 or later, you can also import by resource identity:

```hcl
import {
  to       = terralink_foo_widget.example
  identity = {
    id = "<id>"
  }
}
```

