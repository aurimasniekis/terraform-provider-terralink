terraform {
  required_providers {
    terralink = {
      source = "placeholder/terralink" # replace with the published address
    }
  }
}

variable "foo_api_token" {
  type      = string
  sensitive = true
}

provider "terralink" {
  endpoint = "http://127.0.0.1:8080"
  headers = {
    Authorization = "Bearer ${var.foo_api_token}"
  }
}

resource "terralink_foo_widget" "example" {
  name   = "example"
  region = "eu-west"
  size   = 3
  tags = {
    team = "platform"
  }
}

data "terralink_foo_widget" "example" {
  id = terralink_foo_widget.example.id
}

output "widget_id" {
  value = terralink_foo_widget.example.id
}

output "created_at" {
  value = data.terralink_foo_widget.example.created_at
}
