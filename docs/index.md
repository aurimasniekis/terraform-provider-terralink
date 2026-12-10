---
layout: home
hero:
  name: Terralink
  text: Terraform support for your service, without writing a provider
  tagline: Publish a schema, implement a small HTTP protocol, and your users get typed Terraform resources through one shared provider.
  actions:
    - theme: brand
      text: Get started
      link: /guide/getting-started
    - theme: alt
      text: Author a Link
      link: /authoring/go-sdk
features:
  - title: Real Terraform resources
    details: Typed attributes, plan diffs, replace-on-change, validators, import, drift detection, sensitive values and editor documentation, all from the Link schema.
  - title: Frozen, reproducible contracts
    details: Definitions are resolved and frozen before Terraform sees a schema. A committed .terralink.cache and digest pins keep every plan and apply on the same contract.
  - title: Open protocol, your auth
    details: Plain HTTP+JSON that any language can serve. The Go SDK is stdlib-only, mounts in any framework, and leaves authentication to your service.
  - title: Many Links, many servers
    details: One provider configuration per Link. Aliases target several Links, or several servers of the same Link, with a configurable type prefix.
---

::: warning Pre-release
Terralink is not production-ready yet. Its provider address is `aurimasniekis/terralink`, but no release has been published to the registry. The [readiness report](https://github.com/aurimasniekis/terraform-provider-terralink/blob/main/READINESS.md) lists the GA criteria and which are still open.
:::
