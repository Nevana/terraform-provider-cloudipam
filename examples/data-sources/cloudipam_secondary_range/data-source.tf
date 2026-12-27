data "cloudipam_secondary_range" "pods" {
  subnetwork_id = data.cloudipam_subnetwork.app.id
  name          = "pods"
}
