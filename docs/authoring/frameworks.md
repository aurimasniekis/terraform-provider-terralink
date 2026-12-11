# Web frameworks

`*gateway.Gateway` is a standard `http.Handler`, so it mounts in any Go web framework. Authentication stays in your framework's own middleware. TerraLink never sees it, beyond forwarding the headers your users configure.

Every example on this page comes from [`sdk/adapters/examples`](https://github.com/aurimasniekis/terraform-provider-terralink/tree/main/sdk/adapters/examples). There, each mount sits behind an API-key middleware and passes the [conformance suite](./conformance.md) in CI. Each serves the gateway under `/terraform`, so users configure:

```hcl
provider "tl" {
  link     = "foo"
  endpoint = "https://api.example.com/terraform"
  headers  = { "X-Api-Key" = var.foo_api_key }
}
```

## Creating the gateway

```go
frozen, err := l.Freeze()
if err != nil {
    log.Fatal(err)
}
g := gateway.MustNew([]*link.Frozen{frozen},
    gateway.WithLogger(slog.Default()), // optional: one log line per request
)
```

Pass several `*link.Frozen` values to serve several Links, or several contracts of the same Link while users upgrade.

## Mounting

::: code-group

```go [net/http]
mux := http.NewServeMux()
mux.Handle("/terraform/", http.StripPrefix("/terraform", requireAPIKey(g)))
```

```go [chi]
r := chi.NewRouter()
r.Route("/terraform", func(r chi.Router) {
    r.Use(requireAPIKey)
    r.Mount("/", http.StripPrefix("/terraform", g))
})
```

```go [gorilla/mux]
r := mux.NewRouter()
sub := r.PathPrefix("/terraform").Subrouter()
sub.Use(requireAPIKey)
sub.PathPrefix("/").Handler(http.StripPrefix("/terraform", g))
```

```go [gin]
r := gin.New()
grp := r.Group("/terraform", ginAPIKey)
grp.Any("/*path", gin.WrapH(http.StripPrefix("/terraform", g)))
```

```go [Echo v5]
e := echo.New()
grp := e.Group("/terraform", echoAPIKey)
grp.Any("/*", echo.WrapHandler(http.StripPrefix("/terraform", g)))
```

```go [fasthttp]
// go get github.com/aurimasniekis/terraform-provider-terralink/sdk/adapters/fasthttp
g := gateway.MustNew(links, gateway.WithPathPrefix("/terraform"))
fasthttp.ListenAndServe(addr, fasthttpAPIKey(fasthttpadapter.Handler(g)))
```

```go [Fiber v3]
// go get github.com/aurimasniekis/terraform-provider-terralink/sdk/adapters/fiber
g := gateway.MustNew(links, gateway.WithPathPrefix("/terraform"))
grp := app.Group("/terraform", fiberAPIKey)
fiberadapter.Mount(grp, g)
```

:::

Instead of `http.StripPrefix`, you can create the gateway with `gateway.WithPathPrefix("/terraform")` and mount it unchanged.

Discovery is then served at `/terraform/.well-known/terralink`, and the provider's `endpoint` is the prefix (`https://api.example.com/terraform`). See [Patterns](./patterns.md#mounting-under-a-path-prefix).

### Anything else

`g.Dispatch` is the framework-neutral core that the adapters use. Translate your framework's request into a `gateway.Request`, and the returned `gateway.Response` back:

```go
resp := g.Dispatch(ctx, gateway.Request{
    Method: method, Path: path, Header: header, Body: body,
})
// write resp.Status, resp.Header and resp.Body
```

## Authentication middleware

A TerraLink gateway is an ordinary part of your API. Protect it the way you protect the rest. When a request is rejected, answer with a protocol error body, so Terraform users see a useful message instead of a bare status:

```go
func requireAPIKey(next http.Handler) http.Handler {
    return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Api-Key")), []byte(apiKey)) != 1 {
            w.Header().Set("Content-Type", "application/json")
            w.WriteHeader(http.StatusUnauthorized)
            w.Write([]byte(`{"diagnostics":[{"severity":"error","code":"unauthenticated",` +
                `"summary":"Missing or invalid API key","detail":"Set X-Api-Key in the provider block headers."}]}`))
            return
        }
        next.ServeHTTP(w, r)
    })
}
```

Some things to decide:

- **Schema endpoints.** `GET /terralink/v1/links/{link}/schema` and `/.well-known/terralink` may be public, or need their own credential. Users send schema-fetch headers from `terralink.hcl`, separately from runtime headers. The [Foo gateway](https://github.com/aurimasniekis/terraform-provider-terralink/blob/main/examples/foo-link/cmd/foo-gateway/main.go) uses a separate token for each. To stop serving the schema entirely, use `gateway.WithSchemaEndpoints(false)` and publish the definition another way.
- **Authorization.** Handlers receive the request's `context.Context`, so whatever identity your middleware stores there is available in `Create`, `Read`, and the other handlers. Return `link.Errorf(protocol.CodePermissionDenied, …)` to refuse an operation.
- **Documentation.** Tell users which headers to send in the Link's `AuthNotesMD`. It appears on the generated reference index page.

## Reaching the framework's request

| Framework | Inside a Link handler |
|---|---|
| net/http, chi, gorilla/mux, gin, Echo | `gateway.RequestFromContext(ctx)` returns the `*http.Request` |
| fasthttp | `fasthttpadapter.RequestCtx(ctx)` returns the `*fasthttp.RequestCtx` |
| Fiber | `fiberadapter.FiberCtx(ctx)` returns the `fiber.Ctx` |

## Limits and dependencies

- The gateway limits request bodies to 16 MiB by default (`gateway.WithMaxBodyBytes`). fasthttp and Fiber also apply their own default limit of 4 MiB.
- The fasthttp and Fiber adapters are **separate Go modules**, so their dependencies never reach services that do not use them. The core SDK depends only on the standard library.

## Observability

- `gateway.WithLogger(*slog.Logger)` logs one line per request: request ID, Link, type, operation, status, error code and duration. It never logs headers or values.
- `gateway.WithObserver` receives the same data as an `observe.Event`, for metrics and tracing. See `observe.ExampleFunc`, which counts requests by outcome.
- Handler errors that are not `link.Error`s are logged with their text, but users only see a generic `internal` message.
