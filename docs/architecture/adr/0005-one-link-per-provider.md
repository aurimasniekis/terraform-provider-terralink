# ADR 0005: One Link per provider configuration

**Status:** Accepted

## Context

A project may use several Links, and several servers of the same Link (regions, tenants, environments). Each server needs its own endpoint and credentials.

## Decision

Each provider configuration (default or alias) serves exactly one Link:

- `link` selects it. It may be omitted when `terralink.hcl` declares a single Link.
- `endpoint`, `headers` (sensitive), `timeout`, `max_retries`, `ca_pem` and `tls_server_name` configure it.

A resource or data source used with a configuration for another Link fails with an actionable error.

## Consequences

- Terraform's normal `provider = tl.eu` meta-argument routes resources. Two servers of one Link are two aliases.
- The schema cannot supply or redirect a runtime endpoint.
- Every alias advertises every Link type, because Terraform has one schema per provider type. The link check runs at configure time.
