resource "cloudipam_service_account_token" "ci" {
  service_account_id = cloudipam_service_account.ci.id
  name               = "pipeline"
  expires_in_days    = 90
  renew_before_days  = 30 # replaced by the first apply in the last 30 days

  lifecycle {
    create_before_destroy = true # the old token works until the new one exists
  }
}

# The secret is kept in the state (sensitive). Hand it to the pipeline's secret store, not to an output.
