# Preview the next free /24 of a stage. Allocate with prefix_length on the resource instead.
data "cloudipam_next_available" "preview" {
  stage_id        = cloudipam_stage.prod.id
  prefix_length   = 24
  candidate_count = 3
}
