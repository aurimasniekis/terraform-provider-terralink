# ADR 0006: Open HTTP+JSON protocol; services own authentication

**Status:** Accepted

## Context

Services are written in many languages and run behind existing HTTP stacks with existing authentication. TerraLink must fit into them, not replace them.

## Decision

- Protocol v1 is plain HTTP+JSON with documented endpoints, envelopes and error codes ([reference](../../reference/protocol.md)). Any language can implement it.
- The Go SDK provides **no authentication**. `gateway.Gateway` is an `http.Handler`, with a framework-neutral `Dispatch` underneath. Services wrap it in their own middleware, and handlers receive the request context with whatever identity the middleware attached.
- The provider sends user-configured headers unchanged and never interprets credentials.

## Consequences

- TerraLink adapts to existing authentication schemes (bearer tokens, mTLS through `ca_pem`, API keys, signed headers).
- The SDK depends only on the standard library. It works natively with net/http, chi, gorilla/mux, gin (`gin.WrapH`) and echo (`echo.WrapHandler`).
- Security of authentication is the service's responsibility. The provider guarantees that credentials are not sent to other origins.
