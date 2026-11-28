resource "cloudipam_secondary_range" "pods" {
  subnetwork_id = cloudipam_subnetwork.app.id
  name          = "pods"
  kind          = "pods"
  cidr          = "100.64.0.0/20"
}
