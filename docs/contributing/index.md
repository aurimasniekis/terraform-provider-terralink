# Contributing

Contributions are welcome: bug reports, documentation fixes, new framework adapters, protocol feedback, and above all reports from trying to build a real Link. Discuss larger changes in an issue first. They often touch a design decision recorded in an [ADR](../architecture/index.md#decision-records).

## Repository layout

| Path | Contents |
|---|---|
| `main.go`, `internal/` | The Terraform provider: definitions loader, source fetcher, cache, snapshot, provider, runtime client |
| `sdk/` | The Go SDK, a separate module that depends only on the standard library |
| `sdk/adapters/` | fasthttp and Fiber adapters, and tested mounts for other frameworks. Each is a separate module. |
| `cmd/terralink/` | Author tooling: `validate`, `diff`, `conformance`, `docs` |
| `examples/` | Foo Link (Go and Python) and Platform Link, with runnable Terraform configurations |
| `docs/` | This site (VitePress) |
| `scripts/` | Release smoke test and versioned docs build |

`go.work` joins the root module and `sdk/`. The adapter modules are tested on their own, with `GOWORK=off`.

## Setup

- Go 1.26 or later. `go.mod` pins the toolchain used for releases.
- Terraform 1.6 or later for the acceptance tests.
- Python 3.9 or later, optional, for the Python Link tests.
- Node 24 and pnpm 10 for this site.

## Tests

```sh
gofmt -l .                                       # must print nothing
go vet ./... && (cd sdk && go vet ./...)
go test -race ./... && (cd sdk && go test -race ./...)

# Acceptance tests (in-process provider) and end-to-end tests (real binary
# installed with dev_overrides), both against a real Terraform binary:
TF_ACC=1 TF_ACC_TERRAFORM_PATH="$(command -v terraform)" go test ./internal/provider/ ./internal/e2e/

# Adapters, each its own module:
(cd sdk/adapters/fiber && GOWORK=off go test -race ./...)

# Fuzzing the schema parser:
(cd sdk && go test ./schema -run '^$' -fuzz FuzzParse -fuzztime 60s)

# Soak test through Terraform, with injected faults:
TF_ACC=1 TERRALINK_SOAK=10m go test -run TestSoak -timeout 0 ./internal/e2e/
```

After changing `examples/foo-link/foolink`, regenerate the static definition and its reference pages. CI checks that both are current.

```sh
go run ./examples/foo-link/cmd/foo-export -out examples/foo-link/schemas/foo.schema.json
go run ./cmd/terralink docs --out docs/links/foo examples/foo-link/schemas/foo.schema.json
```

## Documentation site

```sh
cd docs
pnpm install
pnpm dev      # http://localhost:5173/terraform-provider-terralink/
pnpm build    # fails on dead internal links
```

## Guidelines

- **Never weaken the freeze.** Nothing may read definitions from disk or the network after `providerserver.Serve`, and nothing may mutate a snapshot or a `*link.Frozen`.
- **Never leak secrets.** No header values, tokens or sensitive attribute values in logs, errors or test output.
- **Write errors for the person reading them.** Say what happened and which Link, version and digest were involved, then what to do next.
- **Prove it with a test.** A behaviour that matters gets a test that fails without the change.
- **Record design changes** as an ADR in `docs/architecture/adr/`.
- **Commits** follow [Conventional Commits](https://www.conventionalcommits.org/).

## Security issues

Please do not open public issues for vulnerabilities. See [SECURITY.md](https://github.com/aurimasniekis/terraform-provider-terralink/blob/main/SECURITY.md).
