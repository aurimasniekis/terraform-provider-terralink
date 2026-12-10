# Configuration

Terralink has two configuration surfaces:

| Where | Configures | Evaluated |
|---|---|---|
| `terralink.hcl` | **Which** Link definitions the project uses: source, digest pin, schema-fetch settings, type prefix | Once, when each provider process starts, before Terraform sees any schema |
| `provider` blocks | **How** to reach each Link at runtime: endpoint, credentials, TLS, timeouts | By Terraform, per provider configuration |

Terraform requests provider schemas before it evaluates provider blocks. That is why definitions cannot come from the provider block.

## `terralink.hcl`

```hcl
terralink {           # optional block
  version = 1         # required if the block is present
  prefix  = "acme"    # optional, default "tl"
}

link "foo" {
  source  = "https://foo.example.com/terralink/v1/links/foo/schema"
  digest  = "sha256:0ea55008132c6623c100ed63ec910b106f2344496136defbaad869d6dd4cb532"
  headers = { Authorization = "Bearer ${env("FOO_SCHEMA_TOKEN")}" }
  timeout = "10s"
  tls {
    ca_file     = "certs/internal-ca.pem"
    server_name = "foo.internal"
  }
}

link "platform" {
  source = "./schemas/platform.schema.json"
}
```

**Location.** Terralink uses `$TERRALINK_CONFIG` if set, otherwise `terralink.hcl` in Terraform's working directory (the root module, honouring `-chdir`). Without a file, the provider exposes no Link types and warns. Relative paths inside the file resolve relative to the file.

### `terralink` block

| Argument | Description |
|---|---|
| `version` | File format version. Must be `1`. |
| `prefix` | Type-name prefix, default `tl`: `^[a-z][a-z0-9]{0,31}$`, without underscores. Types are named `<prefix>_<link>_<type>`. The `required_providers` local name **must** equal the prefix. To change it later without recreating anything, add `moved` blocks from the old type names to the new ones (Terraform ≥ 1.8). |

### `link "<id>"` block

The label is the Link id (`^[a-z][a-z0-9]{0,31}$`). It must equal `link.id` in the schema document.

| Argument | Description |
|---|---|
| `source` | **Required.** One of:<br>• an `https://` URL: gateway-hosted, CDN, raw GitHub, object storage<br>• an `http://` URL, but only for loopback hosts<br>• a file path. Userinfo in URLs is rejected. |
| `digest` | Optional pin, `sha256:<64 hex>`. The definitions must match it exactly. Without a pin Terralink warns, records the observed digest, and keeps using it until it is refreshed. |
| `headers` | Map of headers sent **only** when fetching the schema, never at runtime, and dropped on cross-origin redirects. `env("NAME")` reads an environment variable when the source is fetched; it is not needed on cache hits. Not allowed for file sources. |
| `timeout` | Schema fetch timeout, from `1s` to `5m`. Default `30s`. |
| `tls { ca_file, server_name }` | Extra CA bundle (PEM) and SNI or verification name for the schema fetch. |

Runtime settings (`endpoint` and so on) are rejected here with an error that points to the provider block.

**Pin production sources.** A URL such as a branch, a moving tag or `latest` can change. `.terralink.cache` keeps runs stable, and a `digest` pin makes the intended contract explicit and reviewable.

## Provider block

```hcl
terraform {
  required_providers {
    tl = { source = "aurimasniekis/terralink" }   # local name == prefix
  }
}

provider "tl" {
  alias       = "foo_eu"
  link        = "foo"
  endpoint    = "https://foo-eu.example.com"
  headers     = { Authorization = "Bearer ${var.foo_eu_token}" }
  timeout     = "30s"
  max_retries = 3
}
```

| Argument | Description |
|---|---|
| `link` | Link id this configuration serves. It may be omitted when `terralink.hcl` declares exactly one Link. |
| `endpoint` | **Required.** Base URL of the Link gateway. `https://` is required except on loopback. No userinfo, query or fragment. |
| `headers` | Sensitive map of headers sent with every runtime request. What they mean (bearer token, API key, …) is up to the service. Reserved protocol headers cannot be overridden. |
| `timeout` | Per-request timeout. Default `30s`. |
| `operation_timeout` | How long to wait for [asynchronous operations](../reference/protocol.md#asynchronous-operations). Default `20m`. Unfinished operations are resumed on the next refresh. |
| `max_retries` | Retries for transient failures, 0–10. Default `3`. See [Protocol: retries](../reference/protocol.md#retries). |
| `ca_pem` | Additional CA certificates (PEM) to trust for the endpoint. |
| `tls_server_name` | Server name for TLS verification. |

Each provider configuration serves **one** Link. To use two servers of the same Link, or several Links, declare aliases and select them with the `provider` meta-argument:

```hcl
resource "tl_foo_widget" "eu" {
  provider = tl.foo_eu
  name     = "eu"
  region   = "eu-west"
}
```

## `.terralink.cache`

The provider maintains `.terralink.cache` next to `terralink.hcl`. It records, for each URL-sourced Link, the source, pin fingerprint, digest, version and full definitions.

- **Commit it.** It works like `.terraform.lock.hcl`: every run, every teammate and every CI job uses the same contract without fetching anything.
- It contains no credentials and no timestamps, so diffs are meaningful.
- When an entry matches the configured source and pin, Terralink makes no network request for that Link.
- When the source or pin changes in `terralink.hcl`, the entry is replaced on the next run.
- File sources are read directly and are not cached.

### Environment variables

| Variable | Effect |
|---|---|
| `TERRALINK_CONFIG` | Path to the definitions file. |
| `TERRALINK_REFRESH` | `all` or a comma-separated list of Link ids. Fetches again and replaces cache entries. This is how you adopt a new version of an unpinned source. |
| `TERRALINK_OFFLINE` | `1` or `true`: never use the network for definitions. A missing cache entry is an error. |
| `TERRALINK_CACHE` | `readonly`: fail instead of changing the cache. Use it in CI with a committed cache. |
| `TERRALINK_CACHE_FILE` | Alternative cache file path. |

## The `terralink_contract` attribute

Every Link resource has a computed `terralink_contract` attribute holding the digest of the contract that last planned it. If definitions change between `terraform plan -out` and `terraform apply`, Terraform stops with *Provider produced inconsistent final plan* and shows both digests. Run `terraform plan` again to review the change under the new contract.
