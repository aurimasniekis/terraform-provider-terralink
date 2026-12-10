# ADR 0004: Contract enforcement through `terralink_contract`

**Status:** Accepted. Supersedes the private-state design in the original plan.

## Context

A saved plan made under one contract must never be applied under another. The original design stored the digest in private state during plan and verified it during apply. Spike S5 showed that this does not work: Terraform re-plans in the apply process, so the saved plan's private state is replaced, and the framework does not expose planned private state in `Create`.

## Decision

Every Link resource gets a computed attribute, `terralink_contract`:

- it is kept from prior state when no other attribute changes;
- otherwise it is set to the snapshot's digest.

The apply process computes its own plan. If it holds a different contract, the attribute differs from the saved plan, and Terraform core fails with "Provider produced inconsistent final plan", which shows both digests.

Every protocol request also carries `contract{link, version, digest}`. Gateways reject digests they do not serve with `incompatible_contract`.

## Consequences

- Terraform core enforces the guard, and the end-to-end test `TestSavedPlanRejectsContractChange` covers it.
- The attribute is visible in plans and state, which makes it easy to tell which contract last touched a resource.
- The `terralink_` attribute prefix is reserved in Link schemas.
