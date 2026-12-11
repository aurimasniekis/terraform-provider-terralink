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
