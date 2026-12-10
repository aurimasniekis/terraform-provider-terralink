# ADR 0008: Configurable type prefix

**Status:** Accepted

## Context

Type names such as `terralink_foo_widget` are long. Teams also want a short, branded prefix.

## Decision

- `terralink.hcl` may set `prefix` (default `terralink`). Types are named `<prefix>_<link>_<type>`.
- Prefixes and link ids match `^[a-z][a-z0-9]{0,31}$`, with no underscores, so names are unambiguous.
- Terraform infers the provider from the text before the first `_`, so the `required_providers` local name must equal the prefix.
- The prefix is project-local and is not part of the contract digest.

## Consequences

- A mismatch between the prefix and the local name is reported by Terraform ("Invalid resource type") before the provider is contacted, so troubleshooting documentation covers it.
- Changing the prefix is supported with `moved` blocks (`MoveState`, Terraform ≥ 1.8): change `prefix`, rename the types in configuration, and add `moved { from = tl_foo_widget.a  to = terralink_foo_widget.a }`. The plan shows a pure move.
