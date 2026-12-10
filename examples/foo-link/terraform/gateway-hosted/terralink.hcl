# Where Terralink gets the Foo Link definitions. Nothing else goes here:
# runtime endpoint and credentials live in the provider block.
terralink {
  version = 1
}

link "foo" {
  # Served by foo-gateway. Plain http is accepted only for loopback.
  source = "http://127.0.0.1:8080/terralink/v1/links/foo/schema"

  # Pin the contract for production. Without a pin Terralink warns and
  # shows the observed digest; .terralink.cache still keeps runs stable.
  # digest = "sha256:..."
}
