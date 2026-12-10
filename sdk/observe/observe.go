// Package observe defines optional, vendor-neutral observability hooks for
// Terralink gateways. Adapt them to Prometheus, OpenTelemetry or anything
// else; the SDK itself depends on none of them.
package observe

import (
	"context"
	"time"
)

// Event describes one handled gateway request.
type Event struct {
	RequestID string
	Method    string
	Path      string
	Link      string
	Type      string
	Op        string
	Status    int
	// Code is the protocol error code, empty on success.
	Code     string
	Duration time.Duration
}

// Observer receives an Event after every request. Implementations must be
// safe for concurrent use and must not block.
type Observer interface {
	Observe(ctx context.Context, ev Event)
}

// Nop discards events.
type Nop struct{}

// Observe implements Observer.
func (Nop) Observe(context.Context, Event) {}

// Func adapts a function to Observer.
type Func func(ctx context.Context, ev Event)

// Observe implements Observer.
func (f Func) Observe(ctx context.Context, ev Event) { f(ctx, ev) }
