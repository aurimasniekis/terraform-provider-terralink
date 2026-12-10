# `terralink` CLI

`terralink` is tooling for **Link authors and CI**. Terraform users never need it: the provider resolves, verifies and caches definitions by itself during ordinary `terraform` commands.

```sh
go install github.com/aurimasniekis/terraform-provider-terralink/cmd/terralink@latest
```

```text
Usage:
  terralink validate <definition.json>...
  terralink diff [--fail-on breaking|warning|never] [--json] <old.json> <new.json>
  terralink conformance --endpoint URL (--schema FILE | --link ID) [flags]
  terralink docs --out DIR [--prefix P] [--check] <definition.json>
  terralink version
```

The exit status is `0` on success, `1` when a check fails, and `2` for usage errors.

## `terralink validate`

Parses and validates Link definitions exactly as the provider does, checks the example HCL in their documentation against the schema, and prints each contract digest.

```sh
terralink validate foo.schema.json platform.schema.json
```

```text
foo.schema.json: ok: foo 1.0.0 (1 resources, 1 data sources) sha256:3235198a02eee238a4af8a80afa42df1e35c4bc2407fd70a7bb59df7da095231
platform.schema.json: ok: platform 1.0.0 (1 resources, 1 data sources) sha256:e2bd5b3d85ee79b9268a0c0891714cb03a87ddae775108faa860ea4df7507a97
```

Problems are listed one per line, with their JSON path. These include:

- schema errors;
- canonical-form violations, such as duplicate keys or non-integer numbers;
- examples that use unknown, read-only or missing required arguments.

Publish the printed digest with each release so users can pin it.

## `terralink diff`

Reports what changes for users moving from one definition to another, classified by impact.

```sh
terralink diff foo-1.0.0.json foo-2.0.0.json
```

```text
foo 1.0.0 (sha256:3235198a02ee…) → 2.0.0 (sha256:22472e797cbc…)

BREAKING resources.widget.attributes.tags: removed; configurations that set it and references to it fail
WARNING  resources.widget.attributes.region.validators: validation tightened: existing configurations may no longer validate
WARNING  resources.widget.attributes.size: changes now replace the resource
INFO     resources.widget.attributes.owner: attribute added
```

| Flag | Default | Meaning |
|---|---|---|
| `--fail-on` | `breaking` | Exit with status 1 for changes at this level or worse: `breaking`, `warning` or `never` |
| `--json` | `false` | Print the changes as a JSON array instead of text |

| Level | Meaning |
|---|---|
| `BREAKING` | Existing configurations or state stop working, for example a removed attribute or type, a newly required attribute, or a type change without a migration |
| `WARNING` | Existing configurations may behave differently, for example tightened validation, a new replace-on-change, or a changed default |
| `INFO` | Safe additions and documentation changes |

Run it in the Link's CI against the last released definition, and in user projects when `.terralink.cache` changes. See [Evolving a Link](../authoring/evolving.md).

## `terralink conformance`

Runs the protocol v1 conformance suite against a **running** gateway, in any language.

```sh
terralink conformance \
  --endpoint https://foo.staging.example.com \
  --link foo \
  --fixtures conformance.json \
  -H 'Authorization: Bearer ${FOO_API_TOKEN}'
```

| Flag | Meaning |
|---|---|
| `--endpoint URL` | **Required.** Gateway base URL, as in the provider block |
| `--schema FILE` | Definition the gateway must serve |
| `--link ID` | Fetch the definition from the gateway's schema endpoint instead of `--schema` |
| `--fixtures FILE` | JSON lifecycle fixtures: `{"resources": {"<type>": {"create": {…}, "update": {…}}}, "data_sources": {"<type>": {"config": {…}}}}` |
| `-H 'Name: value'` | Request header. Repeatable. `${VAR}` in the value is expanded from the environment, which keeps credentials out of shell history. Values are never printed. |
| `--async-timeout` | How long to poll asynchronous operations (default `2m`) |

Exactly one of `--schema` and `--link` is required.

::: warning
Lifecycle checks create, update, import and delete real objects. Point the suite at a test environment.
:::

See [Conformance](../authoring/conformance.md) for every check and the fixture format.

## `terralink docs`

Renders Markdown reference pages for a Link from its definition: `index.md`, `resources/<type>.md` and `data-sources/<type>.md`.

```sh
terralink docs --out docs/foo foo.schema.json
terralink docs --out docs/foo --check foo.schema.json   # in CI
```

| Flag | Default | Meaning |
|---|---|---|
| `--out DIR` | | **Required.** Directory to write the pages to |
| `--prefix P` | `terralink` | Type prefix to document. It rewrites type names in the examples. |
| `--check` | `false` | Write nothing. Exit with status 1 if any page is missing or out of date. |

See [Publishing reference docs](../authoring/publishing-docs.md).

## `terralink version`

Prints the version of the tool.
