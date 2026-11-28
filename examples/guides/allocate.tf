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

# Safe: the server picks a free /24 once; cidr is stored and stays.
resource "cloudipam_subnetwork" "app" {
  stage_id      = cloudipam_stage.prod.id
  name          = "app"
  subnet_type   = "internal"
  prefix_length = 24
}

# Preview only: the answer changes as soon as a prefix is taken.
data "cloudipam_next_available" "preview" {
  stage_id      = cloudipam_stage.prod.id
  prefix_length = 24
}
