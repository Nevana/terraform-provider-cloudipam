# The service account may allocate subnetworks in the stage, and nothing else.
resource "cloudipam_iam_member" "ci_allocates_in_prod" {
  resource_kind = "stage"
  resource_id   = cloudipam_stage.prod.id
  role          = "roles/ipam.allocator"
  member_type   = "serviceAccount"
  member_id     = cloudipam_service_account.ci.id
}

# Everyone in the group may read everything. The root has no id.
resource "cloudipam_iam_member" "network_reads_all" {
  resource_kind = "root"
  role          = "roles/ipam.viewer"
  member_type   = "group"
  member_id     = cloudipam_group.network.id
}
