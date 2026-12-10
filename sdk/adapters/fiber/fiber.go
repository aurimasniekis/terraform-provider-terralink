// Package fiberadapter serves a Terralink gateway with Fiber v3.
//
//	g := gateway.MustNew(links)
//	app := fiber.New()
//	app.Use(yourAuth)
//	fiberadapter.Mount(app, g)
//
// Fiber limits request bodies to 4 MiB by default (Config.BodyLimit); the
// gateway's own limit (gateway.WithMaxBodyBytes) applies on top.
package fiberadapter

import (
	"context"
	"net/http"

	"github.com/gofiber/fiber/v3"

	"github.com/aurimasniekis/terraform-provider-terralink/sdk/gateway"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
)

type ctxKey struct{}

// Handler returns a Fiber handler serving g. Link handlers receive a
// context carrying the fiber.Ctx; FiberCtx returns it.
func Handler(g *gateway.Gateway) fiber.Handler {
	return func(c fiber.Ctx) error {
		h := http.Header{}
		for k, v := range c.Request().Header.All() {
			h.Add(string(k), string(v))
		}
		ctx := context.WithValue(c.Context(), ctxKey{}, c)
		resp := g.Dispatch(ctx, gateway.Request{
			Method: c.Method(), Path: c.Path(), Header: h,
			Body: append([]byte(nil), c.Body()...),
		})
		for k, vs := range resp.Header {
			for _, v := range vs {
				c.Response().Header.Add(k, v)
			}
		}
		return c.Status(resp.Status).Send(resp.Body)
	}
}

// Mount registers the gateway's routes on r (an app or a group). For a
// group, create the gateway with gateway.WithPathPrefix set to the group's
// full prefix.
func Mount(r fiber.Router, g *gateway.Gateway) {
	h := Handler(g)
	r.All(protocol.WellKnownPath, h)
	r.All(protocol.BasePath+"/*", h)
}

// FiberCtx returns the fiber.Ctx from a Link handler's ctx.
func FiberCtx(ctx context.Context) (fiber.Ctx, bool) {
	c, ok := ctx.Value(ctxKey{}).(fiber.Ctx)
	return c, ok
}
