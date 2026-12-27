# The admin token of the default provider creates a token for this run; everything below uses that token.
data "cloudipam_service_account" "ci" {
  name = "sa-ci"
}

ephemeral "cloudipam_service_account_token" "run" {
  service_account_id = data.cloudipam_service_account.ci.id
}

provider "cloudipam" {
  alias = "ci"
  url   = "https://ipam.example.com"
  token = ephemeral.cloudipam_service_account_token.run.token
}
