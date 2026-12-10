# The prefix in terralink.hcl is "tl", so the provider's local name is tl
# and types are named tl_foo_<type>.
terraform {
  required_providers {
    tl = {
      source = "placeholder/terralink" # replace with the published address
    }
  }
}

variable "foo_api_token" {
  type      = string
  sensitive = true
}

# Two servers running the same Link: one provider configuration each.
provider "tl" {
  alias    = "primary"
  link     = "foo"
  endpoint = "http://127.0.0.1:8080"
  headers  = { Authorization = "Bearer ${var.foo_api_token}" }
}

provider "tl" {
  alias    = "secondary"
  link     = "foo"
  endpoint = "http://127.0.0.1:8081"
  headers  = { Authorization = "Bearer ${var.foo_api_token}" }
}

resource "tl_foo_widget" "primary" {
  provider = tl.primary
  name     = "primary"
  region   = "eu-west"
}

resource "tl_foo_widget" "secondary" {
  provider = tl.secondary
  name     = "secondary"
  region   = "us-east"
}
