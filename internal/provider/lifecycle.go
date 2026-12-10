package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/aurimasniekis/terraform-provider-terralink/internal/client"
	"github.com/aurimasniekis/terraform-provider-terralink/sdk/protocol"
)

// metaKey is the private-state key for data Terralink itself keeps per
// instance (separate from the gateway's own private data).
const metaKey = "terralink_meta"

// meta is Terralink's per-instance bookkeeping.
type meta struct {
	// WrittenAt is when Terralink last created or updated the instance
	// (RFC 3339), for lifecycle.read_after_write.
	WrittenAt string `json:"written_at,omitempty"`
	// PendingOp and PendingID identify an asynchronous operation that
	// outlived operation_timeout; the next refresh resumes it.
	PendingOp string `json:"pending_op,omitempty"`
	PendingID string `json:"pending_id,omitempty"`
}

type privateGetter interface {
	GetKey(ctx context.Context, key string) ([]byte, diag.Diagnostics)
}

func getMeta(ctx context.Context, p privateGetter) meta {
	var m meta
	if p == nil {
		return m
	}
	if b, _ := p.GetKey(ctx, metaKey); len(b) > 0 {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func setMeta(ctx context.Context, p privateSetter, m meta, diags *diag.Diagnostics) {
	if p == nil {
		return
	}
	if m == (meta{}) {
		diags.Append(p.SetKey(ctx, metaKey, nil)...)
		return
	}
	b, _ := json.Marshal(m)
	diags.Append(p.SetKey(ctx, metaKey, b)...)
}

func written() meta { return meta{WrittenAt: time.Now().UTC().Format(time.RFC3339)} }

// Polling bounds. minPollInterval is a variable so in-process tests can
// shorten it.
var (
	minPollInterval     = time.Second
	defaultPollInterval = 2 * time.Second
	maxPollInterval     = time.Minute
)

func pollDelay(op *protocol.Operation) time.Duration {
	d := defaultPollInterval
	if op.PollAfter > 0 {
		d = time.Duration(op.PollAfter) * time.Second
	}
	return min(max(d, minPollInterval), maxPollInterval)
}

// await polls an asynchronous operation until it finishes, fails, or
// would outlive operation_timeout. On timeout it returns the latest pending
// response (with any partial state) and a nil final response.
func (r *linkResource) await(ctx context.Context, op string, base protocol.ResourceRequest, first *protocol.ResourceResponse) (final, pending *protocol.ResourceResponse, err error) {
	if first.Operation == nil {
		return first, nil, nil
	}
	deadline := time.Now().Add(r.inst.opTimeout)
	pending = first
	for {
		delay := pollDelay(pending.Operation)
		if time.Now().Add(delay).After(deadline) {
			return nil, pending, nil
		}
		tflog.Debug(ctx, "Terralink: waiting for asynchronous operation", map[string]any{
			"terralink_operation_id": pending.Operation.ID, "terralink_operation_message": pending.Operation.Message, "terralink_poll_in": delay.String(),
		})
		t := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil, pending, ctx.Err()
		case <-t.C:
		}
		poll := base
		poll.IdempotencyKey = ""
		poll.Operation, poll.OperationID = op, pending.Operation.ID
		res, err := r.inst.client.Resource(ctx, "poll "+op+" of "+r.rt.typeName, r.rt.typeID, protocol.OpPoll, &poll, true)
		if err != nil {
			return nil, nil, err
		}
		if res.Operation == nil {
			return res, nil, nil
		}
		if len(res.State) == 0 {
			res.State, res.Private = pending.State, pending.Private
		}
		pending = res
	}
}

func (r *linkResource) stillRunning(op string, pending *protocol.ResourceResponse, saved bool) (string, string) {
	summary := fmt.Sprintf("%s of %s still in progress", op, r.rt.typeName)
	detail := fmt.Sprintf("%s did not finish the %s within operation_timeout (%s); operation %s is still running.",
		r.rt.link.Name(), op, r.inst.opTimeout, pending.Operation.ID)
	switch {
	case op == protocol.OpCreate && saved:
		detail += "\n\nTerralink saved what is known so far, so the object is tracked in state; Terraform marks it tainted because the create did not complete. " +
			"The next refresh (terraform plan or apply) checks the operation again. Once it has finished, run terraform untaint on this resource to keep it instead of replacing it."
	case op == protocol.OpCreate:
		detail += "\n\nThe gateway did not report an identifier yet, so the object is not tracked in state. When the operation finishes, import it instead of applying again."
	case op == protocol.OpUpdate:
		detail += "\n\nThe prior state was kept. The next refresh checks the operation again and records the result."
	default:
		detail += "\n\nRun terraform apply or destroy again later; deleting an instance whose deletion is in progress must succeed."
	}
	detail += "\n\nIncrease operation_timeout in the provider block if operations routinely take longer."
	return summary, detail
}

// recoverCreate runs after a create whose outcome is unknown, for types
// with a natural key: an instance with the planned key values is adopted;
// if there is none, the create is retried once (the gateway enforces the
// key's uniqueness, so a late original cannot become a duplicate).
func (r *linkResource) recoverCreate(ctx context.Context, pr *protocol.ResourceRequest, diags *diag.Diagnostics) (*protocol.ResourceResponse, error) {
	lookup := *pr
	lookup.IdempotencyKey = ""
	found, err := r.inst.client.Resource(ctx, "look up "+r.rt.typeName+" by natural key", r.rt.typeID, protocol.OpLookup, &lookup, true)
	if err == nil {
		diags.AddWarning("Recovered "+r.rt.typeName+" after an interrupted create",
			fmt.Sprintf("The create request's response was lost, but %s found an instance with the planned natural key (%v), so Terralink adopted it instead of creating a duplicate.", r.rt.link.Name(), r.rt.def.Lifecycle.NaturalKey))
		return found, nil
	}
	if !client.IsCode(err, protocol.CodeNotFound) {
		return nil, err
	}
	tflog.Info(ctx, "Terralink: natural-key lookup found nothing after an interrupted create; retrying once")
	return r.inst.client.Resource(ctx, r.opName(protocol.OpCreate), r.rt.typeID, protocol.OpCreate, pr, false)
}

// readAfterWrite retries a read that returned not_found shortly after
// Terralink wrote the instance, for Links declaring read_after_write.
func (r *linkResource) readAfterWrite(ctx context.Context, m meta, req *protocol.ResourceRequest) (*protocol.ResourceResponse, error) {
	notFound := &client.Error{Code: protocol.CodeNotFound}
	window, err := time.ParseDuration(r.rt.def.Lifecycle.ReadAfterWrite)
	if r.rt.def.Lifecycle.ReadAfterWrite == "" || err != nil || m.WrittenAt == "" {
		return nil, notFound
	}
	at, err := time.Parse(time.RFC3339, m.WrittenAt)
	if err != nil {
		return nil, notFound
	}
	until := at.Add(window)
	delay := minPollInterval
	for time.Now().Before(until) {
		wait := min(delay, time.Until(until))
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(wait):
		}
		out, err := r.inst.client.Resource(ctx, r.opName(protocol.OpRead), r.rt.typeID, protocol.OpRead, req, false)
		if !client.IsCode(err, protocol.CodeNotFound) {
			return out, err
		}
		delay = min(delay*2, 10*time.Second)
	}
	return nil, notFound
}
