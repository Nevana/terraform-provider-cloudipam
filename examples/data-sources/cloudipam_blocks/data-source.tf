data "cloudipam_blocks" "ipv4" {
  org_id = data.cloudipam_org.acme.id
  family = "ipv4"
}

output "ranges" {
  value = data.cloudipam_blocks.ipv4.blocks[*].cidr
}
