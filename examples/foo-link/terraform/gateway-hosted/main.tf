terraform {
  required_providers {
    tl = {
      source = "aurimasniekis/terralink"
    }
  }
}

variable "foo_api_token" {
  type      = string
  sensitive = true
}

provider "tl" {
  endpoint = "http://127.0.0.1:8080"
  headers = {
    Authorization = "Bearer ${var.foo_api_token}"
  }
}

resource "tl_foo_widget" "example" {
  name   = "example"
  region = "eu-west"
  size   = 3
  tags = {
    team = "platform"
  }
}

data "tl_foo_widget" "example" {
  id = tl_foo_widget.example.id
}

output "widget_id" {
  value = tl_foo_widget.example.id
}

output "created_at" {
  value = data.tl_foo_widget.example.created_at
}
