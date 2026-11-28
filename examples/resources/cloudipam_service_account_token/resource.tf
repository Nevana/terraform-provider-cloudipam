resource "cloudipam_service_account_token" "ci" {
  service_account_id = cloudipam_service_account.ci.id
  name               = "pipeline"
  expires_in_days    = 90
}

# The secret is kept in the state (sensitive). Hand it to the pipeline's secret store, not to an output.
