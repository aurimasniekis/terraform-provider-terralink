# ADR 0002: `terralink.hcl` declares definition sources only

**Status:** Accepted

## Context

Terraform requests provider schemas **before** it evaluates the provider block, so the provider block cannot supply schema locations. The provider needs another input that is available when the process starts.

## Decision

A project-level `terralink.hcl` declares only where Link definitions come from:

- the `source` (HTTPS URL, loopback HTTP, or a local file);
- an optional `digest` pin;
- schema-fetch `headers` (evaluated lazily with `env()`), `timeout`, and `tls`.

The file is found through `TERRALINK_CONFIG`, otherwise in the working directory. Runtime settings (endpoint, credentials, retries) are rejected in this file with a message that points to the provider block.

## Consequences

- One file controls which contracts a project uses, and it is reviewable in version control.
- Schema-fetch credentials never mix with runtime credentials.
- Remote runners need `terralink.hcl` in the workspace. They should also have `.terralink.cache` or file sources.
