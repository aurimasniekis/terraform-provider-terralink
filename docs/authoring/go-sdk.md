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
- Request values are type-checked against the contract before your handler runs. Mistyped values are rejected with `invalid_argument`.

### Asynchronous operations

For a type with `lifecycle.async`, `Create`, `Update` and `Delete` may start work and return `link.Pending` as their error. The handler must also implement `link.Poller`:

```go
func (h *Jobs) Create(ctx context.Context, req *link.CreateRequest) (*link.CreateResponse, error) {
    job := h.backend.Start(ctx, req.Planned)
    return nil, link.Pending(job.OperationID).
        WithState(map[string]any{"id": job.ID}). // partial state: lets Terraform track the object if waiting times out
        WithPollAfter(5 * time.Second).
        WithMessage("provisioning %s", job.ID)
}

func (h *Jobs) Poll(ctx context.Context, req *link.PollRequest) (*link.PollResponse, error) {
    st, done, err := h.backend.Status(ctx, req.OperationID)
    switch {
    case err != nil:
        return nil, err // the operation failed
    case !done:
        return nil, link.Pending(req.OperationID)
    case req.Operation == "delete":
        return nil, nil
    }
    return &link.PollResponse{State: st}, nil
}
```

`req.Operation` says which operation is being polled. `Config`, `Planned`, `Prior` and `Private` are those of the original request. A finished create or update must keep every known planned value, as a synchronous one does.

### Natural keys

For a type with `lifecycle.natural_key`, implement `link.Finder`. The provider calls it after a create whose response was lost:

```go
func (h *Buckets) Find(ctx context.Context, req *link.FindRequest) (*link.FindResponse, error) {
    name, _ := req.Planned.String("name")
    b, err := h.backend.ByName(ctx, name)
    if errors.Is(err, ErrNoBucket) {
        return nil, link.NotFound("bucket %s", name)
    }
    return &link.FindResponse{State: b}, err
}
```

`Create` must answer `link.Conflict` when an instance with the same key already exists.

## 3. Freeze and serve

```go
frozen, err := l.Freeze() // validates and computes the contract digest; no changes afterwards
if err != nil { log.Fatal(err) }

g := gateway.MustNew([]*link.Frozen{frozen})
http.ListenAndServe(":8080", yourAuthMiddleware(g))
```

`Freeze` validates the whole definition and requires a handler for every type, plus an `Importer` when `import` is enabled, a `Poller` for `async` types and a `Finder` for types with a `natural_key`. After `Freeze`, registering anything returns `link.ErrFrozen`, and everything the frozen Link returns is a copy.

### Mounting in web frameworks

`*gateway.Gateway` is an `http.Handler`. Every mount below is taken from [`sdk/adapters/examples`](https://github.com/aurimasniekis/terraform-provider-terralink/tree/main/sdk/adapters/examples). There it sits behind the framework's own API-key middleware and passes the [conformance suite](./conformance.md) in CI. Each one serves the gateway under `/terraform`, so users set `endpoint = "https://<host>/terraform"`.

| Framework | Mount |
|---|---|
| net/http | `mux.Handle("/terraform/", http.StripPrefix("/terraform", g))` |
| chi | `r.Route("/terraform", func(r chi.Router) { r.Use(auth); r.Mount("/", http.StripPrefix("/terraform", g)) })` |
| gorilla/mux | `sub := r.PathPrefix("/terraform").Subrouter(); sub.Use(auth); sub.PathPrefix("/").Handler(http.StripPrefix("/terraform", g))` |
| gin | `grp := r.Group("/terraform", auth); grp.Any("/*path", gin.WrapH(http.StripPrefix("/terraform", g)))` |
| Echo v5 | `grp := e.Group("/terraform", auth); grp.Any("/*", echo.WrapHandler(http.StripPrefix("/terraform", g)))` |
| fasthttp | `fasthttp.ListenAndServe(addr, fasthttpadapter.Handler(g))` from module `sdk/adapters/fasthttp` |
| Fiber v3 | `fiberadapter.Mount(app, g)` from module `sdk/adapters/fiber`. For a group, create the gateway with `gateway.WithPathPrefix`. |
| anything else | `g.Dispatch(ctx, gateway.Request{Method, Path, Header, Body})` returns a `gateway.Response` |

Instead of `http.StripPrefix`, you can create the gateway with `gateway.WithPathPrefix("/terraform")`.

The fasthttp and Fiber adapters are separate Go modules, so their dependencies never reach services that do not use them. Inside Link handlers, `fasthttpadapter.RequestCtx(ctx)` and `fiberadapter.FiberCtx(ctx)` return the framework's request. With net/http-based frameworks, use `gateway.RequestFromContext(ctx)`. fasthttp and Fiber limit request bodies to 4 MiB by default. The gateway's own limit (`gateway.WithMaxBodyBytes`, default 16 MiB) applies on top.

### Observability

`gateway.WithLogger(*slog.Logger)` logs one line per request, with the request ID, Link, type, operation, status, error code and duration. `gateway.WithObserver` receives the same data as an `observe.Event` for metrics and tracing. See the runnable `observe.ExampleFunc`, which counts requests by outcome. Handler errors that are not `link.Error`s are logged with their text, but users only see a generic message.

## 4. Publish definitions

Users point `terralink.hcl` at your definitions in one of two ways:

- **Gateway-hosted:** `source = "https://foo.example.com/terralink/v1/links/foo/schema"`. The gateway serves it unless you disable it with `gateway.WithSchemaEndpoints(false)`.
- **Static:** export the document and host it anywhere, or commit it next to the Terraform configuration:

  ```go
  frozen.ExportFile("foo.schema.json") // deterministic bytes; same digest as the gateway
  ```

Publish the digest (`frozen.Digest()`) with each release so users can pin it.

Generate reference pages for your users from the same document:

```sh
terralink docs --out docs/foo examples/foo.schema.json            # index.md, resources/*.md, data-sources/*.md
terralink docs --out docs/foo --check examples/foo.schema.json    # in CI: fail if the pages are stale
```

The pages use the Registry's layout: required, optional and read-only attributes, constraints, defaults, nested schemas, import instructions and behaviour notes. They are generated from the docs metadata in your definition. Pass `--prefix` to document a project's prefix. The [Foo Link](../links/foo/) and [Platform Link](../links/platform/) reference pages on this site are produced this way. In Go, use the `sdk/docgen` package.

## 5. Test

`sdk/linktest` runs your handlers through the same planning rules the provider uses, without Terraform:

```go
h := linktest.New(t, frozen)
state := h.Create("widget", map[string]any{"name": "a", "region": "eu-west"})
h.Read("widget", state)
h.Delete("widget", state)
```

`linktest.Server(t, frozen)` starts an `httptest` server for HTTP-level tests.

`linktest.NewFaults(handler, faults...)` wraps any `http.Handler` and injects failures: lost responses (`DropResponse`), unsent requests (`DropRequest`), `Unavailable` and `RateLimited` answers with `Retry-After`, and delays. Use it to check that your idempotency keys and natural keys really prevent duplicates.

`linktest.Conformance(t, handler, mount, frozen, fixtures, headers)` runs the [conformance suite](./conformance.md) against your handler, including your middleware and router, inside `go test`. Before releasing, also run `terralink conformance` against a deployed gateway.

## Changing a Link

See [Evolving a Link](./evolving.md) for the full guide. In short:

- A contract is identified by its digest. **Any** change to the document, including documentation, is a new contract. Bump `Version` accordingly.
- Projects keep using the contract recorded in their `.terralink.cache` or pin until they deliberately adopt the new one. A gateway can serve several contracts at once: pass every supported `*link.Frozen` to `gateway.New`.
- Never delete a type that users may still have in state. Mark it `Removed` first. Terraform cannot read state for a type that no longer exists.
- For incompatible attribute changes, bump `SchemaVersion` and declare `Migrations` (rename, drop, set_default).
