# Patterns

Recipes for situations that come up in most Links. Each one shows the schema and the handler side.

## Optimistic concurrency with a revision

If the backing service guards updates with a revision, ETag or `If-Match`, expose the revision as a computed attribute, keep it in state, and send the **prior** revision on update. When the service says the object changed in the meantime, answer `link.Conflict`, so the user sees the conflict instead of silently overwriting someone else's change.

```go
_ = l.Resource("widget", schema.Resource{
    Identity:  schema.Identity{Attributes: []string{"id"}},
    Lifecycle: schema.Lifecycle{Update: true},
    Attributes: map[string]*schema.Attribute{
        "id":       {Type: schema.TypeString, Computed: true, Stable: true},
        "name":     {Type: schema.TypeString, Required: true},
        // Computed, not stable: it changes on every write.
        "revision": {Type: schema.TypeString, Computed: true},
    },
}, &widgets{})
```

```go
func (h *widgets) Update(ctx context.Context, req *link.UpdateRequest) (*link.UpdateResponse, error) {
    id, _ := req.Prior.String("id")
    revision, _ := req.Prior.String("revision") // what Terraform last saw
    var want Widget
    if err := req.Planned.Decode(&want); err != nil {
        return nil, err
    }
    got, err := h.api.Update(ctx, id, want.Name, ifMatch(revision))
    switch {
    case errors.Is(err, errPreconditionFailed):
        return nil, link.Conflict("widget %s was changed by someone else", id).
            WithDetail("Its revision is no longer %s. Run terraform plan to refresh, then apply again.", revision)
    case err != nil:
        return nil, err
    }
    return &link.UpdateResponse{State: got}, nil // got.Revision is the new revision
}
```

Do the same in `Delete` if the service requires `If-Match` there. `req.Prior` holds the state from the last refresh, so a revision that moved since then is detected.

## Mounting under a path prefix

When the gateway shares a server with other APIs, mount it under a prefix such as `/terraform`. The prefix is stripped before routing, so discovery is served at `<prefix>/.well-known/terralink`, and the Link's endpoints live under `<prefix>/terralink/v1/`. Users put the **prefix** in the provider's `endpoint`:

```go
g := gateway.MustNew(links, gateway.WithPathPrefix("/terraform"))
mux.Handle("/terraform/", requireAPIKey(g)) // GET /terraform/.well-known/terralink
```

```hcl
provider "tl" {
  link     = "foo"
  endpoint = "https://api.example.com/terraform" # the prefix, no trailing slash
}
```

Either `gateway.WithPathPrefix` or `http.StripPrefix` does the job; use one of them, not both. [Web frameworks](./frameworks.md) shows the mount for each framework.

## Free-form objects and JSON

The schema has no "any" type. For a free-form object, such as a JSON policy or a settings blob, declare a `string` attribute and let users fill it with `jsonencode(...)`:

```json
"settings_json": { "type": "string", "optional": true, "description": "Settings as a JSON document." }
```

```hcl
resource "tl_widget" "a" {
  name          = "a"
  settings_json = jsonencode({ retries = 3, regions = ["eu", "us"] })
}
```

Store and return the string **byte for byte**. If the service parses it and your handler returns a re-encoded version (different key order, spacing or number formatting), the value no longer equals the planned one and the plan-consistency check fails the apply. Keep the string the user sent, and keep any normalized form from the service in a separate computed attribute. Users can compare semantically in their own configuration with `jsondecode`.

## Service defaults, normalised and derived values

Terraform shows every unconfigured computed value as `(known after apply)` whenever anything else in the resource changes. Mark values the service keeps with [`keep_prior`](./schema.md#keeping-prior-values), and the plan shows the value Terraform already has:

```json
"tier":     { "type": "string", "optional": true, "computed": true, "keep_prior": {} },
"slug":     { "type": "string", "computed": true, "keep_prior": { "unless_changed": ["name"] } },
"revision": { "type": "int64",  "computed": true }
```

- **Service default.** Optional+computed with `keep_prior: {}`. Users may set it; when they don't, the plan keeps what the service chose. If "unset" must mean "go back to the default", leave the flag off: with it, removing a configured value keeps the last value.
- **Normalised input**, for example case-folded names. TerraLink requires a configured value to come back exactly as configured. Either reject non-canonical input with validators (`pattern`, `one_of`), or keep the user's value as given and expose the normalised one as a separate computed attribute with `keep_prior: { "unless_changed": ["<input>"] }`.
- **Derived value**, such as a slug or a URL. Computed with `unless_changed` listing what it is derived from. If it can change for reasons outside the resource (a position that shifts when a sibling is inserted), leave it unflagged.

The handler side is ordinary: on update, return the value the service holds. That must be the planned value; a handler that changes a kept value breaks the contract, and the SDK reports it as an error.

## Secrets returned once

Some services return a secret only when they create it, such as a webhook signing secret. Store it in a computed, sensitive attribute and keep it across reads and updates:

```json
"signing_secret": { "type": "string", "computed": true, "sensitive": true, "keep_prior": { "unless_changed": ["secret_version"] } },
"secret_version": { "type": "int64", "optional": true }
```

```go
func (h *hooks) Read(ctx context.Context, req *link.ReadRequest) (*link.ReadResponse, error) {
    id, _ := req.Prior.String("id")
    st, err := h.api.Get(ctx, id) // the service no longer returns the secret
    if err != nil {
        return nil, err
    }
    link.CarryPrior(req.Prior, st, "signing_secret", "secret_version")
    return &link.ReadResponse{State: st}, nil
}

func (h *hooks) Update(ctx context.Context, req *link.UpdateRequest) (*link.UpdateResponse, error) {
    st, err := h.api.Update(ctx, req)
    if err != nil {
        return nil, err
    }
    if link.VersionChanged(req.Prior, req.Planned, "secret_version") {
        if st["signing_secret"], err = h.api.RotateSecret(ctx, st["id"]); err != nil {
            return nil, err
        }
    } else {
        link.CarryPrior(req.Prior, st, "signing_secret")
    }
    return &link.UpdateResponse{State: st}, nil
}
```

- Create returns the secret. Read and update return the prior value when the service returns none; `link.CarryPrior` fills nil values in a result from the prior state. In another language, copy the attribute from `prior` into the returned `state` when the service has no value.
- `keep_prior` keeps the secret out of `(known after apply)`; `unless_changed` shows it as unknown when the user bumps `secret_version` to rotate it.
- After an import the secret cannot be recovered and is null. Bump `secret_version` to rotate it and get a new one.
- `sensitive` hides the value in plan output only. The secret is in Terraform state, so protect the state.

## Version-driven actions

A version attribute triggers an action that Terraform cannot see by itself: rotating a secret, or re-sending a [write-only](./schema.md#write-only-attributes) value. Apply one rule:

- On **create**, act.
- On **update**, act only when the version changes **from one non-null value to another**.
- A change from null to a value only records the version.

`link.VersionChanged(req.Prior, req.Planned, "password_version")` implements the update rule. In another language, compare `prior` and `planned`: act when both are non-null and differ.

The rule matters after an import. The version is configuration, so the service doesn't know it and the imported state holds null. Without the rule, the first apply would see null → 1 and rotate a secret or overwrite a password the user only meant to adopt. The rule needs no extra state and works for both `terraform import` and import by identity, which never calls the gateway's import operation.

One trade-off: adding a version attribute for the first time to an existing resource also only records it. Bump it once more to trigger the action.

