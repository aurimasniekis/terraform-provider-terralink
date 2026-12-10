// Package fasthttpadapter serves a TerraLink gateway with fasthttp.
//
//	g := gateway.MustNew(links)
//	fasthttp.ListenAndServe(":8080", fasthttpadapter.Handler(g))
//
// Authentication stays with the service: wrap the returned handler in your
// own fasthttp middleware. Note that fasthttp.Server limits request bodies
// to 4 MiB by default (MaxRequestBodySize); the gateway's own limit
// (gateway.WithMaxBodyBytes) applies on top.
package fasthttpadapter

import (
	"context"
	"net/http"

	"github.com/valyala/fasthttp"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
)

type ctxKey struct{}

// Handler returns a fasthttp handler serving g. Link handlers receive a
// context derived from the *fasthttp.RequestCtx; RequestCtx returns it.
func Handler(g *gateway.Gateway) fasthttp.RequestHandler {
	return func(c *fasthttp.RequestCtx) {
		h := http.Header{}
		for k, v := range c.Request.Header.All() {
			h.Add(string(k), string(v))
		}
		// fasthttp reuses its buffers after the handler returns; the
		// gateway does not retain the body, but copy defensively since
		// Link handlers may.
		body := append([]byte(nil), c.PostBody()...)
		ctx := context.WithValue(c, ctxKey{}, c)
		resp := g.Dispatch(ctx, gateway.Request{Method: string(c.Method()), Path: string(c.Path()), Header: h, Body: body})
		for k, vs := range resp.Header {
			for _, v := range vs {
				c.Response.Header.Add(k, v)
			}
		}
		c.SetStatusCode(resp.Status)
		c.SetBody(resp.Body)
	}
}

// RequestCtx returns the fasthttp request context from a Link handler's ctx.
func RequestCtx(ctx context.Context) (*fasthttp.RequestCtx, bool) {
	c, ok := ctx.Value(ctxKey{}).(*fasthttp.RequestCtx)
	return c, ok
}
