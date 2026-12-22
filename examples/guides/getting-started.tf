terraform {
  required_providers {
    cloudipam = { source = "nevana/cloudipam", version = "0.1.0-alpha.1" }
  }
}

provider "cloudipam" {
  url   = "https://ipam.example.com" # or CLOUDIPAM_URL
  token = var.ipam_token             # or CLOUDIPAM_TOKEN
}

variable "ipam_token" {
  type      = string
  sensitive = true
}

resource "cloudipam_org" "acme" {
  name        = "acme"
  hyperscaler = "aws"
}

resource "cloudipam_block" "main" {
  org_id = cloudipam_org.acme.id
  name   = "main"
  cidr   = "10.0.0.0/8"
}

resource "cloudipam_stage" "prod" {
  block_id      = cloudipam_block.main.id
  stage_type    = "prod"
  prefix_length = 16
}

resource "cloudipam_subnetwork" "app" {
  stage_id      = cloudipam_stage.prod.id
  name          = "app"
  subnet_type   = "internal"
  prefix_length = 24
  region        = "eu-central-1"
}

output "app_cidr" {
  value = cloudipam_subnetwork.app.cidr
}
