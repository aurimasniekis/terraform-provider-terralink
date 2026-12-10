# terralink_platform_service (Resource)

A deployed service on the platform.

Deploys a **service**: a container with replicas, volumes, network exposure and labels.

## Example usage

### Web service

```hcl
resource "terralink_platform_service" "web" {
  name     = "web"
  replicas = 3
  container = {
    image = "nginx:1.27"
  }
}
```

## Schema

### Required

- `container` (Attributes) (see [below for nested schema](#nested-container)) Container specification.
- `name` (String) Unique service name. Changing it replaces the service. Must match `^[a-z][a-z0-9-]{0,62}$`. Changing this forces a new object.

### Optional

- `allowed_cidrs` (Set of String) CIDR ranges allowed to connect.
- `cpu` (Number) CPU cores per replica (arbitrary precision). Defaults to `"0.25"`.
- `health_check` (Attributes Set) (see [below for nested schema](#nested-health_check)) Health checks (unordered).
- `labels` (Map of String) Labels.
- `legacy_mode` (Boolean) Old runtime compatibility. **Deprecated:** legacy_mode has no effect. Instead: remove the attribute. Deprecated since 1.0.0.
- `owner` (Object) Owning team.
- `ports` (List of Number) Exposed ports, in order. Between 1 and 8 items.
- `public` (Boolean) Expose the service publicly. Defaults to `false`.
- `replicas` (Number) Number of replicas. Between 0 and 50. Defaults to `2`.
- `route` (Attributes Map) (see [below for nested schema](#nested-route)) Routes by host name.
- `tier` (String) Service tier. One of `standard` (Shared hosts.), `premium` (Dedicated hosts.). Defaults to `"standard"`.
- `volume` (Attributes List) (see [below for nested schema](#nested-volume)) Mounted volumes.

### Read-Only

- `api_key` (String) API key generated for the service. Sensitive: hidden in plan output, but stored in state.
- `id` (String) Service ID.
- `status` (Object) Runtime status reported by the platform.
- `terralink_contract` (String) Contract digest of the Link definition this instance was last created, updated or imported with. Added and managed by Terralink.

<a id="nested-container"></a>
### Nested schema for `container`

#### Required

- `image` (String) Image reference.

#### Optional

- `command` (List of String) Command override.
- `env` (Map of String) Environment variables.
- `secret_env` (Map of String) Secret environment variables (stored in state). Sensitive: hidden in plan output, but stored in state.

<a id="nested-health_check"></a>
### Nested schema for `health_check`

#### Required

- `path` (String)

#### Optional

- `interval` (Number)

<a id="nested-route"></a>
### Nested schema for `route`

#### Required

- `path_prefix` (String)

#### Optional

- `weight` (Number)

<a id="nested-volume"></a>
### Nested schema for `volume`

#### Required

- `mount_path` (String)
- `name` (String)
- `size_gb` (Number) At least 1.

#### Optional

- `read_only` (Boolean) Defaults to `false`.

## Behaviour

- Creates are idempotent, so the provider safely retries a create whose response was lost.
- Exposes resource identity (`id`) to Terraform 1.12 or later.

## Import

Import ID: the service ID, for example svc-0123456789ab.

```hcl
import {
  to = terralink_platform_service.example
  id = "<import ID>"
}
```

```shell
terraform import terralink_platform_service.example '<import ID>'
```

With Terraform 1.12 or later, you can also import by resource identity:

```hcl
import {
  to       = terralink_platform_service.example
  identity = {
    id = "<id>"
  }
}
```

