# Put a subnetwork into a stage that another repository manages.
data "cloudipam_stage" "prod" {
  block_id = data.cloudipam_block.main.id
  name     = "prod"
}

resource "cloudipam_subnetwork" "app" {
  stage_id      = data.cloudipam_stage.prod.id
  name          = "app"
  subnet_type   = "internal"
  prefix_length = 24
}
