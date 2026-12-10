# ADR 0010: Asynchronous operations and write recovery

**Status:** Accepted

## Context

Some services provision slowly (minutes to hours). Others are eventually consistent, so a read right after a write may miss the object. Some objects have a natural unique key, which makes a lost create response recoverable without idempotency keys. Terraform offers no built-in support for any of this: a provider call either returns a new state or fails.

## Decision

**Asynchronous operations.**
- Types declare `lifecycle.async`. The gateway answers create, update or delete with `202` and an `operation`, and the provider polls `…/{type}/poll`. Polling is a resource operation, not a separate `/operations` resource, so it carries the contract, the prior state and `private` like every other call, and gateways need no extra routing or authorization model.
- The wait is bounded by the provider argument `operation_timeout` (default 20m). The polling interval comes from the gateway's `poll_after`, clamped to 1–60 s.
- On timeout, the provider records the operation in its own private state (`terralink_meta`) so the next refresh resumes polling:
  - **Create** saves the partial state the gateway supplied, merged with known planned values. The apply still fails, so Terraform marks the resource tainted. This is deliberate: the object exists, but Terraform did not see it finish. Without a partial state nothing is saved, and the user is told to import.
  - **Update** keeps the prior state.
  - **Delete** fails, and the resource stays in state.

**Natural keys.** After an ambiguous create (the request may have been processed), a type with `lifecycle.natural_key` gets a `lookup`. A found instance is adopted with a warning. If nothing is found, the create is retried once. Correctness relies on the gateway rejecting duplicate keys with `conflict`, which is documented as a requirement.

**Read after write.** `lifecycle.read_after_write` (at most 10m) makes the provider retry `not_found` reads within that window after its last write. The write time is kept in `terralink_meta`.

Provider bookkeeping lives under its own private-state key, separate from the gateway's opaque `private` value. The two never mix.

## Alternatives considered

- **Blocking until done.** This is simple, but long operations hit CI timeouts, and a cancelled apply loses track of the object.
- **A computed `status` attribute with no polling.** This pushes waiting onto users, through `time_sleep` and retries.
- **Saving a pending create without an error.** Terraform would then believe the object is fully created and in sync, and the plan would hide that it is not ready.

## Consequences

- Links get asynchronous support by declaring it and implementing `Poller`. Synchronous Links are unaffected.
- A timed-out create leaves a tainted resource. The next plan proposes replacement unless the user runs `terraform untaint` once the operation has finished. The error message says so.
- The behaviour is covered by acceptance tests with Terraform. A TerraLink test Link drives every path: polling to completion, timeout and resume, natural-key adoption after a lost response, and read-after-write.
