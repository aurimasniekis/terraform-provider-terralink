---
layout: home
title: Terralink
titleTemplate: Terraform support for your service, without writing a provider

hero:
  name: Terralink
  text: Terraform support for your service, without writing a provider
  tagline: Describe your resources once, serve a small open HTTP protocol, and your users get real, typed Terraform resources through one shared provider.
  image:
    src: /logo.svg
    alt: Terralink
  actions:
    - theme: brand
      text: Get started
      link: /guide/getting-started
    - theme: alt
      text: What is Terralink?
      link: /introduction/what-is-terralink
    - theme: alt
      text: Build a Link
      link: /authoring/

features:
  - icon: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect width="7" height="7" x="14" y="3" rx="1"/><path d="M10 21V8a1 1 0 0 0-1-1H4a1 1 0 0 0-1 1v12a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-5a1 1 0 0 0-1-1H3"/></svg>'
    title: Real Terraform resources
    details: Typed attributes, plan diffs, replace-on-change, validation, import, drift detection, sensitive and write-only values, and hover documentation in the editor.
    link: /introduction/concepts
    linkText: Core concepts
  - icon: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect width="18" height="11" x="3" y="11" rx="2" ry="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/></svg>'
    title: Frozen, reviewable contracts
    details: Definitions are resolved and frozen before Terraform asks for a schema. Digest pins and a committed .terralink.cache keep every plan, apply and teammate on the same contract.
    link: /guide/contracts
    linkText: Pinning and caching
  - icon: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><path d="M12 2a14.5 14.5 0 0 0 0 20 14.5 14.5 0 0 0 0-20"/><path d="M2 12h20"/></svg>'
    title: Open protocol, any language
    details: Plain HTTP and JSON, published as Markdown, OpenAPI and JSON Schema. A black-box conformance runner checks any implementation, in any language.
    link: /authoring/any-language
    linkText: Implement the protocol
  - icon: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M2.586 17.414A2 2 0 0 0 2 18.828V21a1 1 0 0 0 1 1h3a1 1 0 0 0 1-1v-1a1 1 0 0 1 1-1h1a1 1 0 0 0 1-1v-1a1 1 0 0 1 1-1h.172a2 2 0 0 0 1.414-.586l.814-.814a6.5 6.5 0 1 0-4-4z"/><circle cx="16.5" cy="7.5" r=".5" fill="currentColor"/></svg>'
    title: Your auth, your framework
    details: The Go SDK depends only on the standard library and has no opinion about authentication. Mount it in net/http, chi, gin, echo, fasthttp or Fiber.
    link: /authoring/frameworks
    linkText: Framework guide
  - icon: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M3 12a9 9 0 0 1 9-9 9.75 9.75 0 0 1 6.74 2.74L21 8"/><path d="M21 3v5h-5"/><path d="M21 12a9 9 0 0 1-9 9 9.75 9.75 0 0 1-6.74-2.74L3 16"/><path d="M8 16H3v5"/></svg>'
    title: Safe on real networks
    details: Transient failures are retried, and creates only when that is safe, with idempotency keys. Asynchronous operations, eventual consistency, rate limits and ambiguous creates are handled by the protocol, not by each service.
    link: /reference/protocol
    linkText: Protocol v1
  - icon: '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="16" y="16" width="6" height="6" rx="1"/><rect x="2" y="16" width="6" height="6" rx="1"/><rect x="9" y="2" width="6" height="6" rx="1"/><path d="M5 16v-3a1 1 0 0 1 1-1h12a1 1 0 0 1 1 1v3"/><path d="M12 12V8"/></svg>'
    title: Many Links, many servers
    details: One provider configuration per Link. Aliases reach several Links, or several regions of the same Link, under a type prefix you choose.
    link: /guide/multiple-links
    linkText: Multiple Links and servers
---

<div class="tl-section">

<span class="tl-eyebrow">Two sides, one contract</span>

## Your service describes it. Terraform users just write HCL.

<p class="tl-lead">A Link is a schema plus a handful of HTTP handlers. Terralink turns the schema into Terraform resources, so changing what your service offers is a deploy of your service, not a release of a provider.</p>

<div class="tl-grid-2">
<div>

<p class="tl-label"><span class="tl-dot teal"></span> Your service (Go SDK, or any language)</p>

```go
l := link.New(link.Info{ID: "foo", Name: "Foo Link", Version: "1.0.0"})

l.Resource("widget", schema.Resource{
  Identity:  schema.Identity{Attributes: []string{"id"}},
  Lifecycle: schema.Lifecycle{Update: true},
  Attributes: map[string]*schema.Attribute{
    "id": {Type: schema.TypeString,
      Computed: true, Stable: true},
    "name": {Type: schema.TypeString,
      Required: true},
    "region": {Type: schema.TypeString,
      Required: true, ReplaceOnChange: true,
      Validators: &schema.Validators{
        OneOf: []string{"eu-west", "us-east"}}},
    "size": {Type: schema.TypeInt64,
      Optional: true, Computed: true, Default: int64(1)},
  },
}, widgets) // your Create, Read, Update and Delete

frozen, _ := l.Freeze()
g := gateway.MustNew([]*link.Frozen{frozen})
http.ListenAndServe(":8080", yourAuth(g))
```

</div>
<div>

<p class="tl-label"><span class="tl-dot violet"></span> Your users (plain Terraform)</p>

```hcl
# terralink.hcl: where the definitions come from
terralink {
  version = 1
  prefix  = "tl"
}
link "foo" {
  source = "https://foo.example.com/terralink/v1/links/foo/schema"
  digest = "sha256:3235198a02eee238a4af8a80afa42df1e…"
}
```

```hcl
# main.tf
provider "tl" {
  link     = "foo"
  endpoint = "https://foo.example.com"
  headers  = { Authorization = "Bearer ${var.foo_token}" }
}

resource "tl_foo_widget" "api" {
  name   = "api"
  region = "eu-west"
  size   = 3
}
```

</div>
</div>
</div>

<div class="tl-section">

<span class="tl-eyebrow">Plans people can review</span>

## Not a JSON blob. Real Terraform.

<p class="tl-lead">Every attribute is typed, validated and documented from the Link schema. This is unedited output from Terraform 1.17 with Foo Link, the reference Link in the repository.</p>

<div class="tl-grid-2 tl-plans">
<div>

<p class="tl-label"><span class="tl-dot grey"></span> Changing <code>region</code> replaces the widget; <code>size</code> updates</p>

```text
  # tl_foo_widget.api must be replaced
-/+ resource "tl_foo_widget" "api" {
      ~ created_at         = "2026-12-10T14:54:34Z" -> (known after apply)
      ~ id                 = "wdg-77e64c8e96d8" -> (known after apply)
        name               = "api"
      ~ region             = "eu-west" -> "us-east" # forces replacement
      ~ size               = 3 -> 5
        tags               = {
            "team" = "platform"
        }
      ~ token              = (sensitive value)
        # (1 unchanged attribute hidden)
    }

Plan: 1 to add, 0 to change, 1 to destroy.
```

</div>
<div>

<p class="tl-label"><span class="tl-dot grey"></span> Schema validators run at plan time</p>

```text
Error: Invalid Attribute Value Match

  with tl_foo_widget.api,
  on main.tf line 14, in resource "tl_foo_widget" "api":
  14:   name   = "API"

Attribute name must match the pattern ^[a-z0-9][a-z0-9-]*$, got: API

Error: Invalid Attribute Value

  with tl_foo_widget.api,
  on main.tf line 16, in resource "tl_foo_widget" "api":
  16:   size   = 500

Attribute size value must be between 1 and 100, got: 500
```

</div>
</div>
</div>

<div class="tl-section">

<span class="tl-eyebrow">How it works</span>

## One shared provider. One frozen contract per Link.

<p class="tl-lead">The provider learns your schema once, pins it, and never lets it change in the middle of a run. Everything happens inside ordinary <code>terraform</code> commands: there is no extra CLI step and no hosted control plane.</p>

<div class="tl-diagram">

![Terraform talks to the terralink provider, which resolves each Link definition once and then calls the service's Link gateway](/img/how-it-works.svg)

</div>

<ol class="tl-steps">
<li><strong>Resolve.</strong> When Terraform starts the provider, it reads <code>terralink.hcl</code> and takes each Link's definition from the committed <code>.terralink.cache</code>, or fetches it once and checks it against the digest pin.</li>
<li><strong>Freeze.</strong> The definitions are validated and frozen <em>before</em> Terraform asks for a schema, so a run can never see two versions of a Link.</li>
<li><strong>Serve.</strong> Each provider block talks to one Link gateway. Every call carries the contract digest, and a saved plan cannot be applied under different definitions.</li>
</ol>

<p><a href="./introduction/what-is-terralink">Read the introduction →</a></p>

</div>

<div class="tl-section">

<span class="tl-eyebrow">Who it is for</span>

## Built for the people on both ends

<div class="tl-grid-3">
<div class="tl-card">

### Service teams

<p>Offer Terraform support as part of your service, versioned with it.</p>

- No provider code, no Registry, no signing keys
- Go SDK, or the open protocol in any language
- Conformance runner for CI

<a class="tl-more" href="./authoring/">Build a Link →</a>

</div>
<div class="tl-card">

### Platform teams

<p>Give every internal service the same Terraform experience.</p>

- One provider to approve, mirror and upgrade
- Contracts pinned and reviewed in pull requests
- Offline and read-only modes for CI

<a class="tl-more" href="./guide/operations">Run it in production →</a>

</div>
<div class="tl-card">

### Terraform users

<p>Manage internal services like any cloud resource.</p>

- Ordinary resources, data sources and import
- Plans that show exactly what will change
- Editor hover documentation from the schema

<a class="tl-more" href="./guide/getting-started">Try it in five minutes →</a>

</div>
</div>
</div>

<div class="tl-section tl-compare">

<span class="tl-eyebrow">Compared with the alternatives</span>

## Why not write a provider, or use a generic REST provider?

<p class="tl-lead">Writing a provider gives the best experience but costs a team Go, the plugin framework and a release process for every change. Generic HTTP providers avoid that cost but usually give up typed plans. Terralink aims for the first experience at closer to the second cost.</p>

| | Terralink | Your own provider | Generic HTTP/REST provider |
|---|---|---|---|
| Typed attributes and readable plan diffs | Yes | Yes | Usually JSON bodies |
| Replace-on-change, validation, import | From the schema | Hand-written | Varies |
| Ship a change without a provider release | Yes | No | Yes |
| Code your team writes | Schema + handlers | A Terraform provider in Go | Request templates in HCL |
| Plan and apply pinned to one contract | Digest-checked | Provider version | No |
| Registry publishing and signing | Once, shared | Per service | Shared |

<p><a href="./introduction/why">See the full comparison and trade-offs →</a></p>

</div>

<div class="tl-cta">

## Ready to try it?

<p>Run Foo Link locally and manage it with Terraform in about five minutes, or read how to build a Link for your own service.</p>

<div class="tl-buttons">
  <a class="tl-button brand" href="./guide/getting-started">Get started</a>
  <a class="tl-button" href="./authoring/">Build a Link</a>
  <a class="tl-button" href="https://github.com/aurimasniekis/terraform-provider-terralink">View on GitHub</a>
</div>

</div>

<div class="tl-status">

::: warning Pre-release
Terralink has not had its first release yet and is **not production-ready**. The [project status](/project/status) page lists what is verified, what is still open, and what would change that.
:::

</div>
