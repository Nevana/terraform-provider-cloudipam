# A custom role that can do a little more than a built-in one.
data "cloudipam_role" "viewer" {
  id = "roles/ipam.viewer"
}

resource "cloudipam_role" "auditor" {
  name        = "auditor"
  title       = "Auditor"
  permissions = setunion(data.cloudipam_role.viewer.permissions, ["ipam.iam.getPolicy"])
}
