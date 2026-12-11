import { readFileSync } from 'node:fs'
import { defineConfig, type MarkdownOptions } from 'vitepress'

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

const adrs = [
  ['0001-typed-dynamic-types', 'Typed dynamic types'],
  ['0002-definitions-file', 'Definitions file'],
  ['0003-terralink-cache', '.terralink.cache'],
  ['0004-contract-attribute', 'Contract attribute'],
  ['0005-one-link-per-provider', 'One Link per provider'],
  ['0006-open-protocol', 'Open protocol'],
  ['0007-canonical-digest', 'Canonical digest'],
  ['0008-type-prefix', 'Type prefix'],
  ['0009-write-retries', 'Write retries'],
  ['0010-async-and-recovery', 'Async operations and recovery'],
  ['0011-newer-terraform-features', 'Newer Terraform features'],
  ['0012-prior-values-secrets-versions-detach', 'Prior values, secrets, versions, detach'],
  ['0013-digest-excludes-docs', 'Digest excludes documentation'],
].map(([file, text]) => ({ text: `${file.slice(0, 4)}: ${text}`, link: `/architecture/adr/${file}` }))

// Classifies one line of Terraform plan or diagnostic output. Order matters:
// replace (`-/+` or `+/-`) is checked before add and destroy. Diagnostics may
// be boxed (`│ Error: …`), so the header can start with box-drawing characters.
function planLineKind(line: string): string | undefined {
  if (/^[│\s]*Error:/.test(line)) return 'error'
  if (/^[│\s]*Warning:/.test(line)) return 'warning'
  if (/^\s*#/.test(line)) return 'comment'
  if (/^\s*(-\/\+|\+\/-)/.test(line)) return 'replace'
  if (/^\s*\+/.test(line)) return 'add'
  if (/^\s*-/.test(line)) return 'destroy'
  if (/^\s*~/.test(line)) return 'change'
  if (/^\s*<=/.test(line)) return 'read'
  return undefined
}

// Shiki grammar for `tfplan` fences: no tokens of its own.
const tfplanLanguage: NonNullable<MarkdownOptions['languages']>[number] = { name: 'tfplan', scopeName: 'text.tfplan', patterns: [] }

const description = 'Terraform support for your service, without writing a provider. Publish a schema, serve a small open HTTP protocol, and get typed Terraform resources through one shared provider.'

export default defineConfig({
  title: 'TerraLink',
  description,
  base,
  cleanUrls: true,
  lastUpdated: false,
  // Fail the build on dead internal links.
  ignoreDeadLinks: false,
  head: [
    ['link', { rel: 'icon', type: 'image/svg+xml', href: `${base}favicon.svg` }],
    ['meta', { name: 'theme-color', content: '#6544f0' }],
    ['meta', { property: 'og:type', content: 'website' }],
    ['meta', { property: 'og:site_name', content: 'TerraLink' }],
    ['meta', { property: 'og:title', content: 'TerraLink: Terraform support for your service, without writing a provider' }],
    ['meta', { property: 'og:description', content: description }],
    ['meta', { property: 'og:image', content: `${site}og-image.png` }],
    ['meta', { name: 'twitter:card', content: 'summary_large_image' }],
  ],
  markdown: {
    theme: { light: 'github-light', dark: 'github-dark' },
    // `tfplan` fences hold unedited Terraform plan output. They are an empty
    // grammar for Shiki (one plain-text token per line); the transformer below only adds a class per line, so the text
    // (and copying it) is untouched and custom.css does the colouring.
    languages: [tfplanLanguage],
    codeTransformers: [
      {
        name: 'terraform-plan-lines',
        line(node) {
          if (this.options.lang !== 'tfplan') return
          const text = node.children.map((c) => (c.type === 'element' ? c.children.map((t) => (t.type === 'text' ? t.value : '')).join('') : '')).join('')
          const kind = planLineKind(text)
          if (kind) this.addClassToHast(node, 'tf-' + kind)
        },
      },
    ],
  },
  themeConfig: {
    logo: '/logo.svg',
    nav: [
      { text: 'Introduction', link: '/introduction/what-is-terralink', activeMatch: '/introduction/' },
      { text: 'Guide', link: '/guide/getting-started', activeMatch: '/guide/' },
      { text: 'Build a Link', link: '/authoring/', activeMatch: '/authoring/' },
      {
        text: 'Reference',
        activeMatch: '/(reference|links)/',
        items: [
          { text: 'Configuration', link: '/guide/configuration' },
          { text: 'CLI', link: '/reference/cli' },
          { text: 'Protocol v1', link: '/reference/protocol' },
          { text: 'Schema format', link: '/authoring/schema' },
          { text: 'Canonical form and digest', link: '/reference/canonical-json' },
          {
            text: 'Machine-readable',
            items: [
              { text: 'OpenAPI 3.1', link: `${site}schemas/terralink.openapi.v1.json` },
              { text: 'JSON Schema', link: `${site}schemas/terralink.schema.v1.json` },
              { text: 'Canonical test vectors', link: `${site}schemas/canonical-vectors.json` },
            ],
          },
        ],
      },
      {
        text: 'Project',
        activeMatch: '/(project|architecture|contributing)/',
        items: [
          { text: 'Status', link: '/project/status' },
          { text: 'FAQ', link: '/project/faq' },
          { text: 'Architecture', link: '/architecture/' },
          { text: 'Contributing', link: '/contributing/' },
          { text: 'Changelog', link: `${repo}/blob/main/CHANGELOG.md` },
        ],
      },
      versionMenu,
    ],
    sidebar: [
      {
        text: 'Introduction',
        items: [
          { text: 'What is TerraLink?', link: '/introduction/what-is-terralink' },
          { text: 'Why TerraLink', link: '/introduction/why' },
          { text: 'Core concepts', link: '/introduction/concepts' },
        ],
      },
      {
        text: 'Using TerraLink',
        items: [
          { text: 'Quick start', link: '/guide/getting-started' },
          { text: 'Installation', link: '/guide/installation' },
          { text: 'Configuration', link: '/guide/configuration' },
          { text: 'Multiple Links and servers', link: '/guide/multiple-links' },
          { text: 'Pinning, caching and upgrades', link: '/guide/contracts' },
          { text: 'Importing existing objects', link: '/guide/importing' },
          { text: 'Upgrading', link: '/guide/upgrading' },
          { text: 'Running in production', link: '/guide/operations' },
          { text: 'Troubleshooting', link: '/guide/troubleshooting' },
        ],
      },
      {
        text: 'Building Links',
        items: [
          { text: 'Overview', link: '/authoring/' },
          { text: 'Go SDK', link: '/authoring/go-sdk' },
          { text: 'Any language', link: '/authoring/any-language' },
          { text: 'Web frameworks', link: '/authoring/frameworks' },
          { text: 'Patterns', link: '/authoring/patterns' },
          { text: 'Schema format', link: '/authoring/schema' },
          { text: 'Publishing reference docs', link: '/authoring/publishing-docs' },
          { text: 'Evolving a Link', link: '/authoring/evolving' },
          { text: 'Conformance', link: '/authoring/conformance' },
        ],
      },
      {
        text: 'Reference',
        items: [
          { text: 'CLI', link: '/reference/cli' },
          { text: 'Protocol v1', link: '/reference/protocol' },
          { text: 'Canonical form and digest', link: '/reference/canonical-json' },
          {
            text: 'Example Links',
            collapsed: true,
            items: [
              { text: 'Foo Link', link: '/links/foo/' },
              { text: 'tl_foo_widget (resource)', link: '/links/foo/resources/widget' },
              { text: 'tl_foo_widget (data source)', link: '/links/foo/data-sources/widget' },
              { text: 'Platform Link', link: '/links/platform/' },
              { text: 'tl_platform_service (resource)', link: '/links/platform/resources/service' },
              { text: 'tl_platform_service (data source)', link: '/links/platform/data-sources/service' },
            ],
          },
        ],
      },
      {
        text: 'Architecture',
        collapsed: true,
        items: [
          { text: 'Overview', link: '/architecture/' },
          { text: 'Threat model', link: '/architecture/threat-model' },
          { text: 'Decision records', collapsed: true, items: adrs },
        ],
      },
      {
        text: 'Project',
        items: [
          { text: 'Status', link: '/project/status' },
          { text: 'FAQ', link: '/project/faq' },
          { text: 'Contributing', link: '/contributing/' },
          { text: 'Releasing', link: '/contributing/releasing' },
        ],
      },
    ],
    outline: { level: [2, 3] },
    socialLinks: [{ icon: 'github', link: repo }],
    editLink: { pattern: `${repo}/edit/main/docs/:path`, text: 'Edit this page on GitHub' },
    search: { provider: 'local' },
    footer: {
      message: 'Released under the MPL-2.0 License. Early 0.x release for evaluation and pilots: see the project status.',
      copyright: 'Copyright © 2026 Aurimas Niekis',
    },
  },
})
