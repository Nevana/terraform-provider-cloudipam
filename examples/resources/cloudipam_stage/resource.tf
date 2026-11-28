# Let the server pick a free /16 inside the block.
resource "cloudipam_stage" "prod" {
  block_id      = cloudipam_block.main.id
  stage_type    = "prod"
  prefix_length = 16
}
