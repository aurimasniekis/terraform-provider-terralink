# ADR 0011: Write-only attributes and resource identity

**Status:** Accepted

## Context

Terraform 1.11 added write-only attributes: values that live in configuration and never reach plan or state. Terraform 1.12 added resource identity and import by identity. TerraLink supports Terraform 1.6 and later, so these features must not break older versions. They also must not let a Link rely on behaviour that older Terraform silently lacks.

## Decision

**Write-only.**
- `write_only` is an attribute flag in the schema. It is valid only on top-level, configurable resource attributes that are not sets or nested, have no default and no `replace_on_change`, and are not part of the identity or natural key.
- The provider marks the framework attribute `WriteOnly`. The value reaches the gateway in `config` only, and the SDK nulls it in every returned state.
- On Terraform older than 1.11, the framework rejects configurations that set it. A secret is therefore never stored in state by accident.

**Identity.**
- The provider advertises resource identity only when every identity attribute is immutable: stable computed, or required and forcing replacement. Terraform rejects identity changes during refresh and plan, so a mutable identity would turn ordinary updates into errors.
- Identity is derived from state on every operation, and from the prior state first. This covers resources that vanished and state written before identity existed.
- Import by identity follows the framework's passthrough pattern. The provider stores only the identity attributes, and the read after import fetches the rest. Gateways must therefore be able to read an object from its identity attributes alone. This is part of protocol v1 and checked by the conformance suite.

## Consequences

- Acceptance tests are gated by Terraform version: write-only on 1.11 and later, with a rejection test on older versions, and identity on 1.12 and later. CI runs 1.6, 1.10 and 1.17, so every branch of the gating runs.
- Types with mutable identities, such as an updatable required `name`, get no identity. This is documented rather than silently half-supported.
