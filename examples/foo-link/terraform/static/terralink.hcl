# Definitions from a checked-in file: no network needed to load schemas.
# Generate it with: go run ./examples/foo-link/cmd/foo-export
link "foo" {
  source = "../../schemas/foo.schema.json"
}
