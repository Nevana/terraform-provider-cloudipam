resource "cloudipam_subnet_type" "mgmt" {
  slug         = "mgmt"
  display_name = "Management"
}

resource "cloudipam_subnetwork" "mgmt" {
  stage_id      = cloudipam_stage.prod.id
  name          = "mgmt"
  subnet_type   = cloudipam_subnet_type.mgmt.slug
  prefix_length = 26
}
