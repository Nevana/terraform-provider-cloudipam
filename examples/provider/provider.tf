terraform {
  required_providers {
    cloudipam = { source = "nevana/cloudipam", version = "0.1.0-alpha.1" }
  }
}

provider "cloudipam" {
  url   = "https://ipam.example.com" # or CLOUDIPAM_URL
  token = var.ipam_token             # or CLOUDIPAM_TOKEN, an ipam_t_… API token
}

variable "ipam_token" {
  type      = string
  sensitive = true
}

# The server picks the lowest free /24 in the stage; read it from cidr.
resource "cloudipam_subnetwork" "app" {
  stage_id      = "00000000-0000-0000-0000-000000000000" # the ID of an existing stage
  name          = "app"
  subnet_type   = "internal"
  prefix_length = 24
}
