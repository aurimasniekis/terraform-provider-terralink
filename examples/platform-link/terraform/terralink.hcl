# Two Links served by one gateway mounted under /terraform.
terralink {
  version = 1
  prefix  = "acme"
}

link "platform" {
  source = "http://127.0.0.1:8190/terraform/terralink/v1/links/platform/schema"
  headers = {
    X-Api-Key = env("PLATFORM_API_KEY")
  }
}

link "foo" {
  source = "http://127.0.0.1:8190/terraform/terralink/v1/links/foo/schema"
  headers = {
    X-Api-Key = env("PLATFORM_API_KEY")
  }
}
