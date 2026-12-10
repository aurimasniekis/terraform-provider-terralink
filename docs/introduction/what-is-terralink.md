# What is Terralink?

Terralink lets a service offer Terraform support **without anyone writing a Terraform provider**.

The service publishes a declarative description of what it manages (a **Link**) and answers a small, open HTTP+JSON protocol. One shared Terraform provider, `terralink`, reads that description and turns it into ordinary, typed Terraform resources and data sources.

```hcl
resource "tl_foo_widget" "api" {   # a resource from Foo Link
  name   = "api"
  region = "eu-west"               # replace-on-change, declared by the Link
  size   = 3                       # validated at plan time: 1–100
}
```

To Terraform users, a Link's resources behave like those of any hand-written provider. They get:

- plan diffs;
- `# forces replacement` markers;
- validation errors that point at the right line;
- `terraform import` and `import` blocks;
- drift detection;
- sensitive and write-only values;
- hover documentation in the editor.

## The problem it solves

Organisations accumulate internal services: a feature-flag system, a DNS service, a queue platform, an internal developer portal. Teams want to manage them with Terraform like everything else, and they usually end up with one of the following:

- **A custom provider per service.** It gives the best experience, but every service team now owns:
  - a Go codebase built on the plugin framework;
  - a release pipeline with signing keys;
  - a Registry listing;
  - a provider release for every API change.

  Many teams never get there.
- **A generic HTTP/REST provider.** It is cheap to start, but resources become request templates and JSON bodies. Plans are hard to review, and replace-on-change, validation and import depend on each configuration.
- **Scripts around Terraform.** `local-exec` and `null_resource` give no state, no drift detection and no plan.

Terralink is designed to give you the experience of a custom provider at close to the cost of a generic one.

## How it fits together

![Terraform talks to the terralink provider, which resolves each Link definition once and then calls the service's Link gateway](/img/how-it-works.svg)

There are three parts:

| Part | Who owns it | What it is |
|---|---|---|
| **Link** | The service team | A **definition**: a JSON document describing resources, data sources, attributes, validation and documentation. Plus a **gateway**: the HTTP endpoints that create, read, update, delete and import those resources. |
| **`terralink` provider** | Shared, released rarely | One Terraform provider that turns any Link definition into typed resources. It changes only for new Terraform features or protocol versions, never because a Link changed. |
| **Your Terraform project** | Terraform users | `terralink.hcl` says which Links the project uses and where their definitions come from. Provider blocks say which server to talk to and with which credentials. |

A service team can build the gateway with the [Go SDK](../authoring/go-sdk.md), which depends only on the standard library and mounts in any Go web framework. They can also [implement the protocol in any language](../authoring/any-language.md): it is plain HTTP and JSON, published as Markdown, OpenAPI and JSON Schema, with a conformance runner to check an implementation.

## What makes it safe

A provider whose schema comes from the network has to answer an obvious question: what if the definition changes while I'm using it? Terralink's answer is the **frozen contract**:

1. When Terraform starts the provider, Terralink resolves every Link definition **before** Terraform asks for a schema. It reads the definition from the committed `.terralink.cache` when it can, or fetches it once and checks it against an optional digest pin.
2. The definitions are validated and **frozen**. Nothing reads them again for the life of the process, whatever happens on disk or on the network.
3. Each Link's contract is identified by a SHA-256 **digest** of its canonical form. Every request to the gateway carries it, and every resource records it in a computed `terralink_contract` attribute. A saved plan therefore cannot be applied under different definitions.

The [core concepts](./concepts.md) page explains each of these in more detail.

## What Terralink is not

- **Not a hosted service.** There is no Terralink control plane, account or registry. The provider talks to your services directly.
- **Not an extra CLI step.** Everything happens inside ordinary `terraform init`, `plan` and `apply`. The `terralink` command-line tool is for Link *authors* and CI, never required for Terraform users.
- **Not an authentication layer.** Terralink sends the headers you configure and never interprets them. Each service keeps its own authentication and authorization.
- **Not dynamic at runtime.** A running provider never adopts a new definition. Upgrading a Link is a deliberate, reviewable change, like upgrading a provider version.

## Next steps

<div class="tl-next">

- **Try it:** the [quick start](../guide/getting-started.md) runs Foo Link locally and manages it with Terraform in about five minutes.
- **Understand it:** [core concepts](./concepts.md) and [why Terralink](./why.md).
- **Build a Link:** the [authoring overview](../authoring/index.md).

</div>
