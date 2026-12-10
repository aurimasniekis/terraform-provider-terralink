# Authoring a Link in Go

A Link is your service's Terraform surface. You declare resources and data sources as a schema, implement handlers, and serve them over [protocol v1](../reference/protocol.md). You don't need a Terraform provider, a release of the shared provider, or a Terraform dependency.

The Go SDK is a separate module that depends only on the standard library:

```sh
go get github.com/aurimasniekis/terraform-provider-terralink/sdk
```

::: tip Other languages
The protocol is plain HTTP+JSON. Any language can implement a Link by serving the endpoints in the [protocol reference](../reference/protocol.md) and publishing a [schema document](./schema.md).
:::

## 1. Define the Link

```go
l := link.New(link.Info{
    ID:          "foo",                       // used in type names: <prefix>_foo_<type>
    Name:        "Foo Link",
    Version:     "1.0.0",                     // semver of the contract
    Summary:     "Manages widgets in the Foo service.",
    AuthNotesMD: "Send `Authorization: Bearer <token>` in the provider block `headers`.",
})

err := l.Resource("widget", schema.Resource{
    Docs:      schema.Docs{Summary: "A Foo widget.", Category: "Widgets"},
    Identity:  schema.Identity{Attributes: []string{"id"}, ImportIDDescription: "the widget ID"},
    Lifecycle: schema.Lifecycle{Update: true, Import: true},
    Attributes: map[string]*schema.Attribute{
        "id":     {Type: schema.TypeString, Computed: true, Stable: true, Description: "Widget ID."},
        "name":   {Type: schema.TypeString, Required: true, Description: "Display name."},
        "region": {Type: schema.TypeString, Required: true, ReplaceOnChange: true,
                   Validators: &schema.Validators{OneOf: []string{"eu-west", "us-east"}}},
        "size":   {Type: schema.TypeInt64, Optional: true, Computed: true, Default: int64(1)},
    },
}, store) // store implements link.ResourceHandler and link.Importer
```

The full, runnable version is [`examples/foo-link/foolink`](https://github.com/aurimasniekis/terraform-provider-terralink/tree/main/examples/foo-link/foolink).

## 2. Implement handlers

```go
type ResourceHandler interface {
    Create(ctx context.Context, req *link.CreateRequest) (*link.CreateResponse, error)
    Read(ctx context.Context, req *link.ReadRequest) (*link.ReadResponse, error)
    Update(ctx context.Context, req *link.UpdateRequest) (*link.UpdateResponse, error)
    Delete(ctx context.Context, req *link.DeleteRequest) error
}
type Importer interface {
    Import(ctx context.Context, req *link.ImportRequest) (*link.ImportResponse, error)
}
```

- Request values are `value.Object`s. Use `req.Planned.Decode(&myStruct)` to decode into a tagged struct, or `req.Prior.String("id")` for a single attribute.
- Return the full state as any JSON-marshallable value. The SDK checks it against the schema, fills missing attributes with null, and rejects responses that change a known planned value.
- Return errors from `link`:
  - `link.NotFound`: `Read` removes the resource from state, and `Delete` treats it as already deleted.
  - `link.InvalidArgument(path, summary, detail)`: shown on the attribute at `path`.
  - `link.Conflict`, `link.Unavailable`, or `link.Errorf(code, ...)` for other cases.

  Plain errors become `internal` errors, and their text is **not** sent to users. Log them yourself.
- `ctx` carries the HTTP request's context: your authentication middleware's identity, deadlines, and cancellation. `gateway.RequestFromContext(ctx)` returns the original `*http.Request`.

## 3. Freeze and serve

```go
frozen, err := l.Freeze() // validates and computes the contract digest; no changes afterwards
if err != nil { log.Fatal(err) }

g := gateway.MustNew([]*link.Frozen{frozen})
http.ListenAndServe(":8080", yourAuthMiddleware(g))
```

`Freeze` validates the whole definition and requires a handler for every type, plus an `Importer` when `import` is enabled. After `Freeze`, registering anything returns `link.ErrFrozen`, and everything the frozen Link returns is a copy.

### Mounting in web frameworks

`*gateway.Gateway` is an `http.Handler`:

| Framework | Mount |
|---|---|
| net/http | `mux.Handle("/", g)` |
| chi | `r.Mount("/terraform", http.StripPrefix("/terraform", g))` or `gateway.WithPathPrefix("/terraform")` |
| gorilla/mux | `r.PathPrefix("/").Handler(g)` |
| gin | `r.Any("/terralink/*any", gin.WrapH(g))` and `r.GET("/.well-known/terralink", gin.WrapH(g))` |
| echo | `e.Any("/terralink/*", echo.WrapHandler(g))` |
| anything else | `g.Dispatch(ctx, gateway.Request{Method, Path, Header, Body})` returns a `gateway.Response` |

## 4. Publish definitions

Users point `terralink.hcl` at your definitions in one of two ways:

- **Gateway-hosted:** `source = "https://foo.example.com/terralink/v1/links/foo/schema"`. The gateway serves it unless you disable it with `gateway.WithSchemaEndpoints(false)`.
- **Static:** export the document and host it anywhere, or commit it next to the Terraform configuration:

  ```go
  frozen.ExportFile("foo.schema.json") // deterministic bytes; same digest as the gateway
  ```

Publish the digest (`frozen.Digest()`) with each release so users can pin it.

## 5. Test

`sdk/linktest` runs your handlers through the same planning rules the provider uses, without Terraform:

```go
h := linktest.New(t, frozen)
state := h.Create("widget", map[string]any{"name": "a", "region": "eu-west"})
h.Read("widget", state)
h.Delete("widget", state)
```

`linktest.Server(t, frozen)` starts an `httptest` server for HTTP-level tests.

## Changing a Link

- A contract is identified by its digest. **Any** change to the document, including documentation, is a new contract. Bump `Version` accordingly.
- Projects keep using the contract recorded in their `.terralink.cache` or pin until they deliberately adopt the new one. A gateway can serve several contracts at once: pass every supported `*link.Frozen` to `gateway.New`.
- Never delete a type that users may still have in state. Mark it `Removed` first. Terraform cannot read state for a type that no longer exists.
- For incompatible attribute changes, bump `SchemaVersion` and declare `Migrations` (rename, drop, set_default).
