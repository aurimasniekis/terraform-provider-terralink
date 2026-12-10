# Why Terralink

Terralink exists because there is a gap between two common ways of bringing a service into Terraform:

- writing a provider, which works well but is expensive;
- generic HTTP providers, which are cheap but lose most of what makes Terraform useful.

This page compares the options honestly, including when Terralink is the wrong choice.

## The options

### Writing a provider for each service

This is the gold standard, and Terralink copies its user experience on purpose. The costs land on every service team, repeatedly:

- Go and the Terraform plugin framework, including its plan-modifier, unknown-value and state-upgrade rules.
- A release pipeline: cross-compiled binaries, a GPG signing key, a Registry namespace and listing.
- A provider release, and an upgrade by every consumer, for **every** API change, however small.
- Keeping the provider in step with the service, often in a different repository, owned by a different team.

### Generic HTTP or REST providers

These let you describe requests in HCL. They are useful for one-off calls, but as a way to *manage* resources they usually mean:

- request bodies built with `jsonencode`, so plans show a changed JSON string instead of changed attributes;
- no schema, so no validation, defaults or documentation until the request fails at apply time;
- replace-on-change, import and drift handling configured, if at all, per resource by every user;
- nothing that ties a plan to the API version it was made against.

### Terralink

The service describes its resources **once**, as data, and serves a small protocol. The shared provider turns that description into typed resources. The service team writes a schema and handlers in the language and framework it already uses. Terraform users get the experience of a dedicated provider.

## Side by side

| | Terralink | Your own provider | Generic HTTP/REST provider |
|---|---|---|---|
| Typed attributes, readable plan diffs | ✅ | ✅ | ⚠️ Usually JSON bodies |
| Plan-time validation and defaults | ✅ From the schema | ✅ Hand-written | ❌ Usually none |
| Replace-on-change, import, drift detection | ✅ From the schema | ✅ Hand-written | ⚠️ Per configuration, if at all |
| Editor hover documentation | ✅ From the schema | ✅ | ❌ |
| Change resources without a provider release | ✅ Deploy the service | ❌ Release and upgrade | ✅ |
| Language the service team writes | Any (Go SDK provided) | Go | HCL request templates |
| Plan and apply pinned to one API contract | ✅ Digest-checked | ✅ Provider version | ❌ |
| Safe retries, async operations, lost-response recovery | ✅ In the protocol | Hand-written per provider | ❌ Usually none |
| Signing keys and Registry listings to maintain | One, shared | One per service | One, shared |
| Maturity | ⚠️ Pre-release | Proven | Varies |

## When Terralink is the right choice

- You run **several internal services** and want each to offer Terraform support without a provider team per service.
- Your service's API **changes often**, and a provider release for each change is the bottleneck.
- You want **one provider** for security review, mirroring and upgrades, instead of one per service.
- Your service is not written in Go, or its team does not want to own Terraform plugin code.

## When it isn't

- **You already have a well-maintained provider.** There is no reason to replace it.
- **You need behaviour the schema cannot express**, such as cross-attribute plan logic or custom diff suppression. Terralink covers the common cases (validators, defaults, replace-on-change, stable computed values, write-only values, migrations), deliberately and declaratively. A hand-written provider can do anything.
- **You need it in production today, with a support guarantee.** Terralink has not had its first release yet. See the [project status](../project/status.md).
- **You use OpenTofu.** It may work, since Terralink uses the standard plugin protocol, but it is not tested.

## What it costs

Terralink moves cost around rather than removing it:

- **Service teams** still design a schema, implement create, read, update and delete correctly, and keep the contract compatible. The [authoring guide](../authoring/index.md), [`terralink diff`](../reference/cli.md#terralink-diff) and the [conformance runner](../authoring/conformance.md) help, but the design work remains.
- **Terraform users** maintain a small `terralink.hcl` and commit a `.terralink.cache` file, and adopt new Link versions deliberately, much like a lock file.
- **Platform teams** approve, mirror and upgrade one provider, `aurimasniekis/terralink`, which changes only for engine and protocol work.
