# Contributing

## Setup

- Go 1.26+ (see `go.mod`)
- Terraform 1.6+ for acceptance tests
- Python 3.9+ (optional) for the Python Link tests
- Node 24 and pnpm 10 for the docs site

The repository has two Go modules joined by `go.work`:

- `.`: the provider. It requires the tagged `sdk` release; `go.work` points it at the local `sdk/` for development.
- `sdk/`: the SDK. It depends only on the standard library and must not import the plugin framework.

## Tests

```sh
gofmt -l .                                       # must print nothing
go vet ./... && (cd sdk && go vet ./...)
go test -race ./... && (cd sdk && go test -race ./...)

# Acceptance tests (in-process provider) and end-to-end tests (real binary
# installed with dev_overrides), both against a real Terraform binary:
TF_ACC=1 TF_ACC_TERRAFORM_PATH="$(command -v terraform)" go test ./internal/provider/ ./internal/e2e/

# Fuzzing the schema parser:
(cd sdk && go test ./schema -run '^$' -fuzz FuzzParse -fuzztime 60s)
```

After changing `examples/foo-link/foolink`, regenerate the static schema. CI checks that it is up to date.

```sh
go run ./examples/foo-link/cmd/foo-export -out examples/foo-link/schemas/foo.schema.json
```

## Guidelines

- **Never weaken the freeze.** Nothing may read definitions from disk or network after `providerserver.Serve`, and nothing may mutate a snapshot or a `*link.Frozen`.
- **Never leak secrets.** No header values, tokens or sensitive attribute values in logs, errors or test output.
- Write user-facing errors that say what happened, which Link, version and digest were involved, and what to do next.
- Record significant design changes as an ADR in `docs/architecture/adr/`.
- Commits follow [Conventional Commits](https://www.conventionalcommits.org/).
