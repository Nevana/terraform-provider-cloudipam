data "cloudipam_secondary_ranges" "pods" {
  subnetwork_id = data.cloudipam_subnetwork.app.id
  kind          = "pods"
}

output "pod_ranges" {
  value = data.cloudipam_secondary_ranges.pods.secondary_ranges[*].cidr
}
