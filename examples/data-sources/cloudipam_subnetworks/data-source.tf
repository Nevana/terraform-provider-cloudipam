# All internal subnetworks of a team, for example for a firewall rule.
data "cloudipam_subnetworks" "payments" {
  stage_id    = data.cloudipam_stage.prod.id
  subnet_type = "internal"
  labels      = { team = "payments" }
}

output "cidrs" {
  value = data.cloudipam_subnetworks.payments.subnetworks[*].cidr
}
