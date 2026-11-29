resource "cloudipam_identity_provider" "google" {
  id                = "google"
  kind              = "google"
  display_name      = "Google Workspace"
  client_id         = "1234.apps.googleusercontent.com"
  client_secret_env = "IPAM_OIDC_GOOGLE_SECRET" # a variable on the cloud-ipam server; the secret is never stored
  allowed_domains   = ["acme.com"]
}
