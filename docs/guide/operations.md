# Running TerraLink in production

This page covers running Terraform with TerraLink in CI and on remote runners, and what to monitor. The [Configuration](configuration.md) page has the details of each setting.

## Checklist

- **Pin every production Link.** Put `digest = "sha256:…"` on each `link` block. A pinned Link cannot change under you: the pin is checked on every fetch and on every cache hit. Unpinned Links print a warning that shows the digest to pin.
- **Commit `.terralink.cache`.** Treat it like `.terraform.lock.hcl`. Remote runners and CI then get the exact contract you reviewed, with no network access to the schema source.
- **Run CI with `TERRALINK_CACHE=readonly`.** The run fails instead of updating the cache. A cache change can then only reach `main` through a reviewed pull request.
- **Review contract changes with `terralink diff`.** When a refresh changes `.terralink.cache`, diff the old and new definitions in the pull request. `terralink diff --fail-on breaking` fails on breaking changes.
- **Pass credentials through variables or the environment.** Use `sensitive` variables for provider-block `headers`, and `env()` for schema-fetch headers in `terralink.hcl`. TerraLink never logs header values or writes them to the cache.
- **Protect state.** `sensitive` values are stored in state like in any other provider. Prefer `write_only` attributes (Terraform 1.11 and later) for secrets that the service does not need to return.

## CI and remote runners

The provider resolves definitions when Terraform starts it, in this order: file sources, then `.terralink.cache` entries, then the network. A CI job therefore needs:

| Need | How |
|---|---|
| No network access to schema sources | A committed `.terralink.cache`, or file sources (`source = "./schemas/foo.json"`) |
| Fail if the contract would change | `TERRALINK_CACHE=readonly` |
| Never touch the network for definitions | `TERRALINK_OFFLINE=1` (stricter: a missing entry is an error) |
| Terraform runs in a different directory from `terralink.hcl` | `TERRALINK_CONFIG=/path/to/terralink.hcl` |
| Cache file elsewhere, for example a read-only checkout | `TERRALINK_CACHE_FILE=/writable/path/.terralink.cache` |

Example GitHub Actions step:

```yaml
- name: terraform plan
  env:
    TERRALINK_CACHE: readonly
    TF_VAR_foo_token: ${{ secrets.FOO_TOKEN }}
  run: terraform plan -input=false
```

HCP Terraform, Terraform Enterprise and Atlantis upload or check out the working directory. A committed `terralink.hcl` and `.terralink.cache` travel with it, and need no extra setup. Environment variables such as `TERRALINK_CACHE` are set as workspace environment variables.

## Adopting a new Link version

1. Run `TERRALINK_REFRESH=foo terraform plan` locally. The provider fetches the source again and rewrites the entry in `.terralink.cache`.
2. Update the `digest` pin to the new digest that the warning or the cache shows.
3. Review the change with `terralink diff`, then commit `terralink.hcl` and `.terralink.cache` together.

The [Upgrading](upgrading.md) guide covers state migrations and saved plans.

## Resources that only detach

Some resource types adopt an object that exists independently, such as an attachment or an ownership record, and their delete only removes that link. Their definition declares `lifecycle.detach_on_delete`, their reference page says so, and every plan that destroys or replaces one warns:

```text
Warning: Destroying tl_foo_attachment only detaches it

Foo Link declares that deleting a tl_foo_attachment removes only Terraform's management of it. The object itself remains in Foo Link after destroy.
```

A plan that replaces the resource warns the same way (`Replacing tl_foo_attachment only detaches the old object`): the old object remains in the service, and a new one is created.

Destroy then succeeds and removes the resource from state, and a replacement removes the old one from state. Clean up the object in the service yourself if you no longer need it.

## Logging

TerraLink writes to Terraform's provider log. Use `TF_LOG_PROVIDER=INFO`, or `DEBUG` for more detail, and `TF_LOG_PATH` to write to a file. At `INFO` it logs:

| Message | Fields |
|---|---|
| `terralink link frozen` | `link`, `version`, `digest` and `origin` (`file`, `cache` or `fetched`), once per Link and provider process |
| `TerraLink provider configured` | `terralink_link`, `terralink_link_version`, `terralink_contract` and `terralink_endpoint` (without query string), once per provider configuration |
| Remote object removed or not found | The resource type and Link |

Every request carries an `X-Request-Id`, which appears in error messages. Gateways built with the SDK log it with the outcome code, so the two sides can be correlated. Header values are never logged. The end-to-end test `TestCredentialsAreNeverLoggedOrStored` checks this at `TRACE`.

## Timeouts and retries

| Setting | Default | Where |
|---|---|---|
| Schema fetch timeout | 30s (at most 5m) | `terralink.hcl` `timeout` |
| Per-request timeout | 30s | provider `timeout` |
| Asynchronous operation timeout | 20m | provider `operation_timeout` |
| Retries for transient failures | 3 (0–10). Backoff from 500ms to 10s with jitter. `Retry-After` is honoured up to 60s. | provider `max_retries` |

Creates are retried only when the request provably never reached the service, when the service answered `rate_limited` or `unavailable`, or when the type declares `idempotent_create`. Interrupting Terraform (Ctrl-C) cancels in-flight requests immediately.

## Performance

Each provider process loads, verifies and converts its Link definitions once, before serving Terraform. Measured on an Apple M1 Max (see `BenchmarkProviderStartup`):

| Definition size | Startup cost per process |
|---|---|
| 1 type, 10 attributes | ~0.14 ms |
| 50 types, 30 attributes each | ~8.5 ms |
| 200 types, 50 attributes each | ~47 ms |

A cache hit makes no network calls. Gateway overhead in the SDK is about 10 µs per request, not counting the handler.

## For Link operators

- **Authentication** is your middleware's job. The SDK has none. See [Web frameworks](../authoring/frameworks.md).
- **Keep serving old contracts** while users upgrade. A gateway can serve several frozen versions, and it answers `incompatible_contract` for digests it does not serve.
- **Observe** requests with `gateway.WithObserver`. Each event carries the Link, type, operation, status, outcome code and duration.
- **Check conformance** with `terralink conformance` against a staging deployment before publishing a new version.
- **Throttle** with `link.RateLimited(retryAfter, …)`. The provider waits and retries.
