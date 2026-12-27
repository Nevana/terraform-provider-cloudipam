data "cloudipam_group" "network" {
  name = "network"
}

resource "cloudipam_iam_member" "network_owns_acme" {
  resource_kind = "org"
  resource_id   = data.cloudipam_org.acme.id
  role          = "roles/ipam.owner"
  member_type   = "group"
  member_id     = data.cloudipam_group.network.id
}
