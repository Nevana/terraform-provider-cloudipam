# The tree already exists. Describe it, then import each object (see the guide).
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
  block_id   = cloudipam_block.main.id
  stage_type = "prod"
  cidr       = "10.0.0.0/16"
}

resource "cloudipam_subnetwork" "app" {
  stage_id    = cloudipam_stage.prod.id
  name        = "app"
  subnet_type = "internal"
  cidr        = "10.0.0.0/24"
}
