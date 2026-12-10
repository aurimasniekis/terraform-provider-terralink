# Publishing reference docs

A Link's users need what a provider's Registry page gives them: every argument and attribute, its constraints, examples and import instructions. A Link's types do not appear on the Terraform Registry, since they are not part of the provider's own schema. Terralink therefore generates that documentation from the definition instead.

## Write docs into the definition

Documentation metadata is part of the definition at every level:

- **Link:** `name`, `summary`, `description_md`, `homepage`, `support`, and `auth_notes_md`, which tells users which headers to send.
- **Types:** `summary`, `description_md`, `category`, `examples`, `notes` and `see_also`, plus `identity.import_id_description`, which describes the import ID.
- **Attributes:** `description`, `description_md`, `example`, and `one_of_docs` for allowed values.
- **Deprecations:** `message`, `since`, `removal_after` and `replacement`.

See [the schema reference](./schema.md#documentation) for every field. In the Go SDK, these are the `schema.Docs` fields and `link.Info`.

The same metadata reaches users in three places:

1. **Editor hover.** The provider sets each type's and attribute's description, so `terraform-ls` and `terraform providers schema -json` show it.
2. **Terraform diagnostics.** Deprecation messages are shown as Terraform warnings.
3. **Reference pages**, generated with `terralink docs`.

## Generate the pages

```sh
terralink docs --out docs/foo foo.schema.json
```

```text
wrote 3 pages to docs/foo
```

```text
docs/foo/
├── index.md                 # the Link: summary, authentication, every type
├── resources/widget.md      # one page per resource
└── data-sources/widget.md   # one page per data source
```

Each page follows the Terraform Registry's layout:

- example usage;
- **Required**, **Optional** and **Read-Only** attributes, with types, constraints, defaults, and sensitive or write-only notes;
- nested schemas, with anchors;
- behaviour notes, such as replace-on-change, asynchronous operations and natural keys;
- import by ID, and by identity where supported.

The [Foo Link](../links/foo/) and [Platform Link](../links/platform/) pages on this site are generated this way, unedited.

### Prefix

Write examples in the definition with the default `tl_` prefix. To document for a team that uses another prefix, such as `prefix = "acme"`, pass `--prefix`. Type names and examples are then rewritten:

```sh
terralink docs --out docs/foo --prefix acme foo.schema.json
```

### Keep them current in CI

`--check` writes nothing. It exits with status 1 if any page is missing or out of date:

```sh
terralink docs --check --out docs/foo foo.schema.json
```

```text
3 pages up to date in docs/foo
```

`terralink validate` also parses every example in the definition and checks it against the schema. It reports unknown arguments, read-only arguments and missing required arguments, so examples cannot drift from the resources they describe.

## Where to publish

The output is plain Markdown with standard headings and GitHub-style alerts, so it fits most documentation tools: your service's developer portal, a VitePress, Docusaurus or MkDocs site, or a `docs/` directory rendered by GitHub. Publish the contract digest alongside each version so users can pin it.

In Go, the generator is the `sdk/docgen` package: `docgen.Render(parsed, docgen.Options{Prefix: "tl"})`.
