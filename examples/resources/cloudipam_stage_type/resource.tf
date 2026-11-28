resource "cloudipam_stage_type" "perf" {
  slug         = "perf"
  display_name = "Performance"
  sort_order   = 35
}

resource "cloudipam_stage" "perf" {
  block_id      = cloudipam_block.main.id
  stage_type    = cloudipam_stage_type.perf.slug
  prefix_length = 16
}
