resource "cloudipam_role" "reader" {
  name        = "net-reader"
  title       = "Network reader"
  permissions = ["ipam.orgs.get", "ipam.blocks.get", "ipam.stages.get", "ipam.subnetworks.get"]
}
