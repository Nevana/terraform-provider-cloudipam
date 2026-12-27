data "cloudipam_stages" "prod" {
  block_id   = data.cloudipam_block.main.id
  stage_type = "prod"
}

output "prod_ranges" {
  value = data.cloudipam_stages.prod.stages[*].cidr
}
