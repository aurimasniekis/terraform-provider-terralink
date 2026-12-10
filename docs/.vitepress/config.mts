import { readFileSync } from 'node:fs'
import { defineConfig } from 'vitepress'

const repo = 'https://github.com/aurimasniekis/terraform-provider-terralink'
const site = 'https://aurimasniekis.github.io/terraform-provider-terralink/'

// Versioned docs: the site root is built from main; each released tag listed
// in versions.json is built separately into v/<tag>/ by
// scripts/build-docs.sh, which sets DOCS_BASE and DOCS_VERSION.
const base = process.env.DOCS_BASE ?? '/terraform-provider-terralink/'
const current = process.env.DOCS_VERSION ?? 'main'
const released: string[] = JSON.parse(readFileSync(new URL('../versions.json', import.meta.url), 'utf8'))
const versionMenu = {
  text: current === 'main' ? 'main (unreleased)' : current,
  items: [
    { text: 'main (unreleased)', link: site },
    ...released.map((v) => ({ text: v, link: `${site}v/${v}/` })),
    { text: 'Changelog', link: `${repo}/blob/main/CHANGELOG.md` },
  ],
}

export default defineConfig({
  title: 'Terralink',
  description: 'Ship Terraform support for your service as a Link, without writing a provider.',
  base,
  cleanUrls: true,
  lastUpdated: false,
  // Fail the build on dead internal links.
  ignoreDeadLinks: false,
  themeConfig: {
    nav: [
      { text: 'Guide', link: '/guide/getting-started' },
      { text: 'Authoring', link: '/authoring/go-sdk' },
      { text: 'Reference', link: '/reference/protocol' },
      { text: 'Architecture', link: '/architecture/' },
      versionMenu,
    ],
    sidebar: [
      {
        text: 'Using Terralink',
        items: [
          { text: 'Getting started', link: '/guide/getting-started' },
          { text: 'Configuration', link: '/guide/configuration' },
          { text: 'Upgrading', link: '/guide/upgrading' },
          { text: 'Running in production', link: '/guide/operations' },
          { text: 'Troubleshooting', link: '/guide/troubleshooting' },
        ],
      },
      {
        text: 'Authoring Links',
        items: [
          { text: 'Go SDK', link: '/authoring/go-sdk' },
          { text: 'Schema reference', link: '/authoring/schema' },
          { text: 'Evolving a Link', link: '/authoring/evolving' },
          { text: 'Conformance', link: '/authoring/conformance' },
        ],
      },
      {
        text: 'Example Link reference',
        collapsed: true,
        items: [
          { text: 'Foo Link', link: '/links/foo/' },
          { text: 'terralink_foo_widget (resource)', link: '/links/foo/resources/widget' },
          { text: 'terralink_foo_widget (data source)', link: '/links/foo/data-sources/widget' },
          { text: 'Platform Link', link: '/links/platform/' },
          { text: 'terralink_platform_service (resource)', link: '/links/platform/resources/service' },
          { text: 'terralink_platform_service (data source)', link: '/links/platform/data-sources/service' },
        ],
      },
      {
        text: 'Reference',
        items: [
          { text: 'Protocol v1', link: '/reference/protocol' },
          { text: 'Canonical form and digest', link: '/reference/canonical-json' },
        ],
      },
      {
        text: 'Contributing',
        items: [{ text: 'Releasing', link: '/contributing/releasing' }],
      },
      {
        text: 'Architecture',
        items: [
          { text: 'Overview', link: '/architecture/' },
          { text: 'Threat model', link: '/architecture/threat-model' },
          { text: 'ADR 0001: Typed dynamic types', link: '/architecture/adr/0001-typed-dynamic-types' },
          { text: 'ADR 0002: Definitions file', link: '/architecture/adr/0002-definitions-file' },
          { text: 'ADR 0003: .terralink.cache', link: '/architecture/adr/0003-terralink-cache' },
          { text: 'ADR 0004: Contract attribute', link: '/architecture/adr/0004-contract-attribute' },
          { text: 'ADR 0005: One Link per provider', link: '/architecture/adr/0005-one-link-per-provider' },
          { text: 'ADR 0006: Open protocol', link: '/architecture/adr/0006-open-protocol' },
          { text: 'ADR 0007: Canonical digest', link: '/architecture/adr/0007-canonical-digest' },
          { text: 'ADR 0008: Type prefix', link: '/architecture/adr/0008-type-prefix' },
          { text: 'ADR 0009: Write retries', link: '/architecture/adr/0009-write-retries' },
          { text: 'ADR 0010: Async operations and recovery', link: '/architecture/adr/0010-async-and-recovery' },
          { text: 'ADR 0011: Newer Terraform features', link: '/architecture/adr/0011-newer-terraform-features' },
        ],
      },
    ],
    socialLinks: [{ icon: 'github', link: repo }],
    editLink: { pattern: `${repo}/edit/main/docs/:path` },
    search: { provider: 'local' },
    footer: { message: 'Released under the MPL-2.0 License. Pre-release software.' },
  },
})
