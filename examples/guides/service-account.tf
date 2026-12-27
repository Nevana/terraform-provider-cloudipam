terraform {
  required_providers {
    cloudipam = { source = "nevana/cloudipam", version = "0.1.0-alpha.1" }
  }
}

provider "cloudipam" {} # CLOUDIPAM_URL, and the token of a super admin in CLOUDIPAM_TOKEN

resource "cloudipam_service_account" "opentofu" {
  name = "sa-opentofu"
}

# It may create orgs and everything in them. Grant less where you can, for example roles/ipam.editor on one org.
resource "cloudipam_iam_member" "opentofu" {
  resource_kind = "root"
  role          = "roles/ipam.owner"
  member_type   = "serviceAccount"
  member_id     = cloudipam_service_account.opentofu.id
}

resource "cloudipam_service_account_token" "opentofu" {
  service_account_id = cloudipam_service_account.opentofu.id
  name               = "pipeline"
  expires_in_days    = 90
  renew_before_days  = 30

  lifecycle {
    create_before_destroy = true # the old token works until the new one exists
  }
}

output "token" {
  value     = cloudipam_service_account_token.opentofu.token
  sensitive = true
}
