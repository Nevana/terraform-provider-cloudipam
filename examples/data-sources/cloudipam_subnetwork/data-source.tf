data "cloudipam_subnetwork" "app" {
  stage_id = data.cloudipam_stage.prod.id
  name     = "app"
}

output "app_cidr" { value = data.cloudipam_subnetwork.app.cidr }
