# Pinning, caching and upgrades

A Link's definition can come from the network, but your plans must not change because someone deployed a service. This page follows one Link through a project's life: the first run, pinning, sharing the contract with the team and CI, and adopting a new version deliberately.

The [core concepts](../introduction/concepts.md) explain the terms used here: *contract*, *digest*, *snapshot*.

## First run: TerraLink records what it saw

Suppose `terralink.hcl` declares Foo Link without a pin:

```hcl
link "foo" {
  source = "https://foo.example.com/terralink/v1/links/foo/schema"
}
```

On the first `terraform plan`, the provider fetches the definition, validates it, freezes it and records it in `.terralink.cache`. Because nothing pinned it, Terraform shows a warning with the digest it observed:

```tfplan
Warning: TerraLink: Link "foo" is not pinned

Link "foo" is not pinned. Fetched version 1.0.0 with digest
sha256:0ea55008132c6623c100ed63ec910b106f2344496136defbaad869d6dd4cb532 from
https://foo.example.com/terralink/v1/links/foo/schema and recorded it in
.terralink.cache. To pin it explicitly, add digest =
"sha256:0ea55008132c6623c100ed63ec910b106f2344496136defbaad869d6dd4cb532" to
the link block in terralink.hcl.
```

Even without a pin, later runs keep using the recorded contract. They do not fetch again until you ask them to.

## Pin it

Copy the digest into `terralink.hcl`:

```hcl
link "foo" {
  source = "https://foo.example.com/terralink/v1/links/foo/schema"
  digest = "sha256:0ea55008132c6623c100ed63ec910b106f2344496136defbaad869d6dd4cb532"
}
```

A pin makes the intended contract explicit and reviewable in `terralink.hcl` itself:

- A fetched definition that does not match the pin is an error. The provider exposes no Link types until the mismatch is resolved.
- A cache entry that does not match the pin is rejected too, even if someone edited the cache file consistently.
- Changing the pin makes the next run fetch the source again and verify it against the new digest.

Link owners publish the digest of each release, and `terralink validate` prints it. Pin every Link you use in production.

## Commit `.terralink.cache`

The cache is a plain JSON file next to `terralink.hcl`. For each URL-sourced Link it holds the source, a fingerprint of the source and pin, the digest, the version and the full definition:

```json
{
  "format": "terralink.cache/v1",
  "links": {
    "foo": {
      "digest": "sha256:0ea55008132c6623c100ed63ec910b106f2344496136defbaad869d6dd4cb532",
      "document": { "…": "the full Link definition" },
      "fingerprint": "sha256:65029b1e711fdd5356a1fde34b33fdffb4b8dc4d0e90e1ed963dd063e9cf06ee",
      "source": "https://foo.example.com/terralink/v1/links/foo/schema",
      "version": "1.0.0"
    }
  }
}
```

Commit it, as you would `.terraform.lock.hcl`:

- **Same contract everywhere.** Teammates, CI and remote runners such as HCP Terraform, Terraform Enterprise and Atlantis use exactly the definitions you reviewed.
- **No network needed for definitions.** A matching entry is used without any request, so a schema endpoint outage does not break plans.
- **Reviewable upgrades.** Adopting a new Link version is a visible diff in a pull request.

The file contains no credentials and no timestamps. Schema-fetch headers are never stored, and the output is deterministic, so it only changes when a contract does. Concurrent provider processes write it atomically under a lock.

::: tip File sources
A Link whose `source` is a local file (`source = "./schemas/foo.schema.json"`) is read directly on every run and is not cached. Commit the file itself. This is the simplest option when the Link owner publishes definitions as release assets.
:::

## When the Link changes

Say the Foo team deploys version 1.1.0 of their definition. **Nothing changes for your project.** Your cache entry or pin still names 1.0.0, so the provider never fetches again. The Foo gateway keeps accepting requests for 1.0.0 for as long as it serves that contract.

If the gateway stops serving your contract, operations fail with a clear `incompatible_contract` error that names the Link, the version and the digest. Nothing is changed on the server. That is the signal to upgrade.

## Adopting a new Link version

1. **See what changes.** Read the Link's changelog, or compare the definitions yourself:

   ```sh
   terralink diff old.schema.json new.schema.json
   ```

   ```text
   foo 1.0.0 (sha256:0ea55008132c…) → 1.1.0 (sha256:038edd6688b4…)

   WARNING  resources.widget.attributes.region.validators: validation tightened: existing configurations may no longer validate
   INFO     resources.widget.attributes.owner: attribute added
   ```

2. **Adopt it.**
   - **Pinned:** change the `digest` in `terralink.hcl`. The next run fetches and verifies the new definition.
   - **Unpinned:** run once with `TERRALINK_REFRESH=foo` (or `TERRALINK_REFRESH=all`):

     ```sh
     TERRALINK_REFRESH=foo terraform plan
     ```

3. **Review the plan.** Any differences come from the new definition, such as a changed default. Resources that the plan updates also record the new contract in `terralink_contract`.
4. **Apply, and commit** `terralink.hcl` and `.terralink.cache` together.

A plan saved with `-out` under the old contract cannot be applied after the switch. Terraform stops with *Provider produced inconsistent final plan* and shows both digests, and nothing is changed. Run `terraform plan` again.

## CI: make contract changes impossible to sneak in

Set `TERRALINK_CACHE=readonly` in CI. Then a run fails, instead of updating the cache, whenever the cache would have to change. A contract change can only reach your main branch as a reviewed change to `.terralink.cache`.

```yaml
- name: terraform plan
  env:
    TERRALINK_CACHE: readonly
  run: terraform plan -input=false
```

Add `terralink diff --fail-on breaking` to the pull request checks that touch `.terralink.cache` to catch breaking contract changes automatically. See [Running in production](./operations.md) for a complete checklist.

## Offline and air-gapped runs

With `TERRALINK_OFFLINE=1`, the provider never uses the network for definitions. Every Link must have a matching cache entry or be a file source, otherwise the run fails with an error naming the Link. Combine it with a committed cache for air-gapped runners.

Only *definitions* work offline. The gateways in your provider blocks must still be reachable to manage resources.

## Environment variables

| Variable | Effect |
|---|---|
| `TERRALINK_REFRESH` | `all`, or a comma-separated list of Link ids: fetch again and replace their cache entries. |
| `TERRALINK_CACHE=readonly` | Fail instead of changing the cache. |
| `TERRALINK_OFFLINE=1` | Never fetch definitions. A missing cache entry is an error. |
| `TERRALINK_CONFIG` | Path to `terralink.hcl`, when Terraform runs elsewhere. |
| `TERRALINK_CACHE_FILE` | Alternative cache path, for example on a read-only checkout. |

Full details are in [Configuration](./configuration.md#environment-variables).
