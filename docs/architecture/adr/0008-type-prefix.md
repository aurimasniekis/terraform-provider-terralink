# ADR 0008: Configurable type prefix

**Status:** Accepted. Revised before the first release: the default prefix changed from `terralink` to `tl`.

## Context

Type names such as `terralink_foo_widget` are long. Teams also want a short, branded prefix.

## Decision

- Types are named `<prefix>_<link>_<type>`. The default prefix is `tl`, so most projects never set it. `terralink.hcl` may set another `prefix`.
- Prefixes and link ids match `^[a-z][a-z0-9]{0,31}$`, with no underscores, so names are unambiguous.
- Terraform infers the provider from the text before the first `_`, so the `required_providers` local name must equal the prefix.
- The prefix is project-local and is not part of the contract digest.

## Consequences

- Because the default local name `tl` differs from the provider type `terralink`, every project declares `tl = { source = "aurimasniekis/terralink" }` in `required_providers`, and `terraform plan -generate-config-out` writes `provider = terralink`, which users must remove. Short type names in every resource block were judged worth that one line.
- A mismatch between the prefix and the local name is reported by Terraform ("Invalid resource type") before the provider is contacted, so troubleshooting documentation covers it.
- Changing the prefix is supported with `moved` blocks (`MoveState`, Terraform ≥ 1.8): change `prefix`, rename the types in configuration, and add `moved { from = tl_foo_widget.a  to = acme_foo_widget.a }`. The plan shows a pure move.
