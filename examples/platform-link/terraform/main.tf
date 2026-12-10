terraform {
  required_providers {
    acme = {
      source = "aurimasniekis/terralink"
    }
  }
}

variable "platform_api_key" {
  type      = string
  sensitive = true
}

# One provider configuration per Link, even when they share a gateway.
provider "acme" {
  alias    = "platform"
  link     = "platform"
  endpoint = "http://127.0.0.1:8190/terraform"
  headers  = { X-Api-Key = var.platform_api_key }
}

provider "acme" {
  alias    = "foo"
  link     = "foo"
  endpoint = "http://127.0.0.1:8190/terraform"
  headers  = { X-Api-Key = var.platform_api_key }
}

resource "acme_foo_widget" "frontend" {
  provider = acme.foo
  name     = "frontend"
  region   = "eu-west"
}

resource "acme_platform_service" "web" {
  provider = acme.platform
  name     = "web"
  replicas = 3
  cpu      = 0.5
  labels = {
    widget = acme_foo_widget.frontend.id
  }

  container = {
    image = "nginx:1.27"
    env   = { WIDGET_TOKEN_SET = "true" }
  }

  volume = [
    { name = "data", size_gb = 10, mount_path = "/data" },
  ]

  route = {
    "web.example.com" = { path_prefix = "/" }
  }
}

output "service_status" {
  value = acme_platform_service.web.status
}
