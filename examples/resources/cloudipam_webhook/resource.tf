resource "cloudipam_webhook" "ops" {
  name    = "ops"
  kind    = "slack"
  url_env = "IPAM_WEBHOOK_OPS" # set on the cloudipam server
  events  = ["alert.firing", "alert.resolved"]
}

# Signed with the secret, so that the receiver can check where the request comes from.
resource "cloudipam_webhook" "inventory" {
  name       = "inventory"
  kind       = "json"
  url_env    = "IPAM_WEBHOOK_INVENTORY_URL"
  secret_env = "IPAM_WEBHOOK_INVENTORY_SECRET"
  events     = ["node.created", "node.deleted"]
}

resource "cloudipam_webhook" "network_team" {
  name       = "network-team"
  kind       = "email"
  recipients = ["network@example.com"]
  digest     = true # one mail for everything new instead of one per event
}
