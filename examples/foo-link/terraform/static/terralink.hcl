# Definitions from a checked-in file: no network needed to load schemas.
# Generate it with: go run ./examples/foo-link/cmd/foo-export
terralink {
  version = 1
  prefix  = "tl"
}

link "foo" {
  source = "../../schemas/foo.schema.json"
}
